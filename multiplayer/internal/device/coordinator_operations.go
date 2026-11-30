package device

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"agentcommander.network/pilot/internal/identity"
)

type coordinatorOperation struct {
	RunID       string    `json:"run_id"`
	WorkerID    string    `json:"worker_id"`
	OperationID string    `json:"operation_id"`
	SourceID    string    `json:"source_id"`
	State       string    `json:"state"`
	ObservedAt  time.Time `json:"observed_at"`
}

// The acknowledgement stays in the local send journal, outside the owner API.
type coordinatorProjection struct {
	coordinatorOperation
	PublishedAt *time.Time `json:"published_at,omitempty"`
}

func (p *coordinatorProjection) pending() bool {
	return p != nil && p.State != "" && (p.PublishedAt == nil || !p.ObservedAt.Equal(*p.PublishedAt))
}

func (p *coordinatorProjection) active() bool {
	return p != nil && (p.State == "queued" || p.State == "processing")
}

func (p *coordinatorProjection) withState(state string) *coordinatorProjection {
	if p == nil || p.State == state ||
		p.State == "completed" || p.State == "failed" || p.State == "cancelled" {
		return p
	}
	next := *p
	next.State = state
	now := time.Now().UTC()
	if !now.After(p.ObservedAt) {
		now = p.ObservedAt.Add(time.Nanosecond)
	}
	next.ObservedAt = now
	return &next
}

// A verified active receipt renews liveness even when its state has not
// changed. Nearby reads coalesce, and retries of the owner publication do not
// run through this receipt path.
func (p *coordinatorProjection) withVerifiedState(state string) *coordinatorProjection {
	if !p.active() || p.State != state {
		return p.withState(state)
	}
	now := time.Now().UTC()
	if now.Sub(p.ObservedAt) < time.Second {
		return p
	}
	next := *p
	next.ObservedAt = now
	return &next
}

func (a *Agent) coordinatorSource(s identity.Session) string {
	return key(a.cfg.Relay + "\x00" + s.User + "\x00" + s.Device)
}

// Callers hold this journal's gate. Only a committed journal change can enter
// the publication index.
func (a *Agent) saveSubmission(path string, r *sendRecord) error {
	if err := save(path, r); err != nil {
		return err
	}
	a.indexCoordinatorSubmission(path, r.Coordinator)
	return nil
}

func (a *Agent) indexCoordinatorSubmission(path string, projection *coordinatorProjection) {
	a.coordinatorIndexMu.Lock()
	defer a.coordinatorIndexMu.Unlock()
	if !projection.pending() && !projection.active() {
		delete(a.coordinatorOperations, path)
		return
	}
	if a.coordinatorOperations == nil {
		a.coordinatorOperations = make(map[string]bool)
	}
	a.coordinatorOperations[path] = true
	select {
	case a.coordinatorWake <- struct{}{}:
	default:
	}
}

func (a *Agent) coordinatorSubmissionPaths() []string {
	a.coordinatorIndexMu.Lock()
	defer a.coordinatorIndexMu.Unlock()
	paths := make([]string, 0, len(a.coordinatorOperations))
	for path := range a.coordinatorOperations {
		paths = append(paths, path)
	}
	return paths
}

var accountDirectory = regexp.MustCompile("^[0-9a-f]{64}$")

// Recover unacknowledged outcomes once after restart. A running status from a
// previous process or relay identity needs another live receipt before it can
// show a spinner again. We may still publish its last known uncertainty.
func (a *Agent) loadCoordinatorOperations(ctx context.Context) {
	a.coordinatorLoadMu.Lock()
	defer a.coordinatorLoadMu.Unlock()
	if a.coordinatorOperationsLoaded {
		return
	}
	accounts, err := os.ReadDir(a.cfg.Dir)
	if err != nil {
		return
	}
	loaded := true
	for _, account := range accounts {
		if !account.IsDir() || !accountDirectory.MatchString(account.Name()) {
			continue
		}
		dir := filepath.Join(a.cfg.Dir, account.Name(), "submissions")
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			if err := a.recoverCoordinatorSubmission(ctx, path); err != nil {
				loaded = false
			}
		}
	}
	a.coordinatorOperationsLoaded = loaded
}

func (a *Agent) recoverCoordinatorSubmission(ctx context.Context, path string) error {
	unlock, err := a.lockSubmission(ctx, path)
	if err != nil {
		return err
	}
	defer unlock()
	a.coordinatorIndexMu.Lock()
	tracked := a.coordinatorOperations[path]
	a.coordinatorIndexMu.Unlock()
	if tracked {
		return nil // A receipt already observed in this process is current.
	}
	r, err := readSendRecord(path)
	if err != nil {
		return nil
	}
	if r.Coordinator.active() {
		r.Coordinator = r.Coordinator.withState("delivery_unknown")
		return a.saveSubmission(path, &r)
	}
	a.indexCoordinatorSubmission(path, r.Coordinator)
	return nil
}

// Mark live rows uncertain once their network identity is unavailable or
// replaced. Terminal receipts remain independently publishable on sign-out.
func (a *Agent) expireCoordinatorOperations(ctx context.Context, s identity.Session) {
	a.loadCoordinatorOperations(ctx)
	for _, path := range a.coordinatorSubmissionPaths() {
		unlock, err := a.lockSubmission(ctx, path)
		if err != nil {
			return
		}
		r, err := readSendRecord(path)
		if err == nil && r.Coordinator.active() && (s.User == "" || r.Coordinator.SourceID != a.coordinatorSource(s)) {
			r.Coordinator = r.Coordinator.withState("delivery_unknown")
			_ = a.saveSubmission(path, &r)
		}
		unlock()
	}
}

func (a *Agent) coordinatorOperationsLoop() {
	retry := time.NewTicker(5 * time.Second)
	defer retry.Stop()
	for {
		a.publishCoordinatorOperations(a.ctx)
		select {
		case <-a.ctx.Done():
			return
		case <-a.coordinatorWake:
		case <-retry.C:
		}
	}
}

func (a *Agent) publishCoordinatorOperations(ctx context.Context) {
	if !filepath.IsAbs(a.cfg.CommanderSocket) {
		return
	}
	a.loadCoordinatorOperations(ctx)
	paths := a.coordinatorSubmissionPaths()
	slices.Sort(paths)

	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", a.cfg.CommanderSocket)
	}}
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	for _, path := range paths {
		// Atomic journal replacement means a reader sees a complete snapshot.
		r, err := readSendRecord(path)
		if err != nil || !r.Coordinator.pending() || ctx.Err() != nil {
			continue
		}
		snapshot := r.Coordinator.coordinatorOperation
		if err := publishCoordinatorOperation(ctx, client, snapshot); err != nil {
			var status statusError
			if errors.As(err, &status) && status.code < http.StatusInternalServerError {
				// A rejected or removed run must not block other updates.
				continue
			}
			return
		}
		unlock, err := a.lockSubmission(ctx, path)
		if err != nil {
			return
		}
		current, err := readSendRecord(path)
		if err == nil && current.Coordinator != nil && current.Coordinator.coordinatorOperation == snapshot {
			current.Coordinator.PublishedAt = &snapshot.ObservedAt
			_ = a.saveSubmission(path, &current)
		}
		unlock()
	}
}

func publishCoordinatorOperation(ctx context.Context, client *http.Client, op coordinatorOperation) error {
	b, err := json.Marshal(op)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://commander/v1/network/coordinator-operation", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return statusError{code: response.StatusCode, message: "local Commander did not accept the operation status"}
	}
	return nil
}

// A remote receipt can authenticate admission and relay-side denials without
// result bytes. A peer completion or decline needs its signed result.
type coordinatorAggregate struct {
	queued, processing, completed, failed, cancelled, unknown bool
}

func (a *coordinatorAggregate) add(status string, signed bool) {
	switch status {
	case "pending":
		a.queued = true
	case "processing":
		a.processing = true
	case "completed":
		a.completed = a.completed || signed
		a.unknown = a.unknown || !signed
	case "declined":
		a.failed = a.failed || signed
		a.unknown = a.unknown || !signed
	case "expired", "denied":
		a.failed = true
	case "revoked":
		a.cancelled = true
	default:
		a.unknown = true
	}
}

func (a coordinatorAggregate) state() string {
	switch {
	case a.unknown:
		return "delivery_unknown"
	case a.processing:
		return "processing"
	case a.queued:
		return "queued"
	case a.failed || a.cancelled && a.completed:
		return "failed"
	case a.cancelled:
		return "cancelled"
	case a.completed:
		return "completed"
	default:
		return "delivery_unknown"
	}
}

func (a *Agent) bindCoordinatorOperation(path string, r *sendRecord, owner *coordinatorOperation) error {
	if owner == nil {
		return nil
	}
	current := r.Coordinator
	if current != nil {
		if current.RunID != owner.RunID || current.WorkerID != owner.WorkerID ||
			current.OperationID != owner.OperationID || current.SourceID != owner.SourceID {
			return errors.New("submission belongs to a different coordinator or network identity")
		}
		return nil
	}
	r.Coordinator = (&coordinatorProjection{coordinatorOperation: *owner}).withState("delivery_unknown")
	return a.saveSubmission(path, r)
}

func (a *Agent) updateCoordinatorOperation(path string, r *sendRecord, state string) error {
	next := r.Coordinator.withState(state)
	if next == r.Coordinator {
		return nil
	}
	r.Coordinator = next
	return a.saveSubmission(path, r)
}
