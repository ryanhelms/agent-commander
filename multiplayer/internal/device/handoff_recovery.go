package device

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"

	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/identity"
)

const maxHandoffReplays = 3

// Recovery is journaled before the initial POST. A crash after the relay
// commits but before the device sees the response still leaves the same wire.
type handoffRecovery struct {
	Device    string `json:"device"`
	Confirmed bool   `json:"confirmed,omitempty"`
	Replays   int    `json:"replays,omitempty"`
}

func handoffUnauthorized(err error) bool {
	var status statusError
	var auth identity.HTTPError
	return errors.As(err, &status) && status.code == http.StatusUnauthorized ||
		errors.As(err, &auth) && auth.Status == http.StatusUnauthorized
}

func recoverableHandoffError(err error) bool {
	if err == nil || errors.Is(err, ErrPinMismatch) {
		return false
	}
	var status statusError
	if errors.As(err, &status) {
		return status.code == http.StatusUnauthorized || status.code == http.StatusRequestTimeout ||
			status.code == http.StatusTooManyRequests || status.code >= 500
	}
	var refresh *refreshError
	if errors.As(err, &refresh) {
		return !refresh.terminal
	}
	var transport *url.Error
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	return errors.As(err, &transport) || errors.As(err, &syntax) || errors.As(err, &shape) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// A concurrent refresh may already have replaced the rejected access token.
// Reuse it only for the same signed-in user and enrolled device.
func (a *Agent) renewHandoff(ctx context.Context, rejected identity.Session) (identity.Session, error) {
	a.authMu.Lock()
	defer a.authMu.Unlock()
	a.mu.Lock()
	current := a.creds.Session
	a.mu.Unlock()
	if current.User == "" || current.User != rejected.User || current.Device != rejected.Device {
		return rejected, errors.New("local identity changed")
	}
	if err := ctx.Err(); err != nil {
		return rejected, err
	}
	if current.AccessToken != rejected.AccessToken {
		return current, nil
	}
	return a.renew(ctx, current)
}

// Only reads may be retried directly after renewal. A POST with an ambiguous
// result always goes through reconcileHandoff.
func (a *Agent) readHandoff(ctx context.Context, s identity.Session, read func(identity.Session) error) (identity.Session, error) {
	err := read(s)
	if !handoffUnauthorized(err) {
		return s, err
	}
	current, err := a.renewHandoff(ctx, s)
	if err != nil {
		return s, err
	}
	return current, read(current)
}

// reconcileHandoff uses the normal authenticated, sender-device-scoped
// submission receipt. Only a positive absence allows the identical wire to
// be replayed, so the relay's original ID, digest and grants still govern it.
func (a *Agent) reconcileHandoff(ctx context.Context, s identity.Session, path string, record *sendRecord, sendErr error) (any, error) {
	if s.Device != record.HandoffRecovery.Device {
		return nil, errors.New("hand-off belongs to a different enrolled device")
	}
	part, err := segment(record.Wire.ID)
	if err != nil {
		return nil, err
	}
	if sendErr != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	var res control.Submission
	read := func(current identity.Session) error {
		return a.remote(ctx, current, http.MethodGet, "/v1/submissions/"+part, nil, &res)
	}
	if handoffUnauthorized(sendErr) {
		s, err = a.renewHandoff(ctx, s)
		if err == nil {
			err = read(s)
		}
	} else {
		s, err = a.readHandoff(ctx, s, read)
	}
	if err == nil {
		return a.projectObservedSubmission(s, path, record, res)
	}
	if updateErr := a.updateCoordinatorOperation(path, record, "delivery_unknown"); updateErr != nil {
		return nil, updateErr
	}
	var status statusError
	if !errors.As(err, &status) || status.code != http.StatusNotFound {
		if record.pendingAudit() && recoverableHandoffError(err) {
			return handoffRecoveryView(record), nil
		}
		return nil, err
	}
	if record.HandoffRecovery.Confirmed {
		return nil, err
	}
	if !record.pendingAudit() {
		return handoffRecoveryView(record), nil
	}
	a.mu.Lock()
	current := a.creds.Session
	a.mu.Unlock()
	if current.User != s.User || current.Device != s.Device {
		return nil, errors.New("local identity changed")
	}
	now := time.Now().UTC()
	expired := slices.ContainsFunc(record.Wire.Children, func(c control.Addressed) bool {
		return !c.ExpiresAt.After(now)
	})
	if expired || record.HandoffRecovery.Replays >= maxHandoffReplays {
		for i := range record.Audit {
			entry := &record.Audit[i]
			if entry.Outcome != "pending" {
				continue
			}
			entry.Outcome = "uncertain"
			entry.Summary = "Commander could not confirm the original hand-off."
			if expired {
				entry.Outcome = "expired"
				entry.Summary = "The hand-off expired before the relay could confirm delivery."
			}
			entry.Ended = now
		}
		if err := a.saveSubmission(path, record); err != nil {
			return nil, err
		}
		a.updateRequesterAudit(s.User, record.Wire.ID, false)
		return handoffRecoveryView(record), nil
	}
	record.HandoffRecovery.Replays++
	if err := a.saveSubmission(path, record); err != nil {
		return nil, err
	}
	res, err = a.postSubmission(ctx, s, path, record, false)
	if err != nil {
		if recoverableHandoffError(err) {
			return handoffRecoveryView(record), nil
		}
		return nil, err
	}
	return a.projectObservedSubmission(s, path, record, res)
}

func handoffRecoveryView(record *sendRecord) map[string]any {
	rows := make([]map[string]any, 0, len(record.Wire.Children))
	for _, child := range record.Wire.Children {
		status, state, failure := "running", "recovering", "Waiting for the relay to confirm the original hand-off."
		i := slices.IndexFunc(record.Audit, func(e AuditEntry) bool { return e.Request == child.ID })
		if !record.HandoffRecovery.Confirmed && i >= 0 && record.Audit[i].Outcome != "pending" {
			status, failure = record.Audit[i].Outcome, record.Audit[i].Summary
			state = status
		}
		rows = append(rows, map[string]any{"id": child.ID, "resource": child.Resource, "action": child.Action,
			"status": status, "state": state, "failure": failure})
	}
	return map[string]any{"id": record.Wire.ID, "children": rows}
}
