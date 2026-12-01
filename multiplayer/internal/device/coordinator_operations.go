package device

import (
	"bytes"
	"cmp"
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

	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/identity"
)

var (
	coordinatorSourceID  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	coordinatorReceiptID = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

type coordinatorOrigin struct {
	RunID       string `json:"run_id"`
	WorkerID    string `json:"worker_id"`
	OperationID string `json:"operation_id"`
}

func (origin coordinatorOrigin) submissionID() string {
	return key(origin.RunID + "\x00" + origin.WorkerID + "\x00" + origin.OperationID)
}

type coordinatorOriginKey struct{}
type submissionGenerationKey struct{}

type coordinatorRetirement struct {
	account string
	source  string
}

var errSubmissionIdentityChanged = errors.New("local identity changed")

func (a *Agent) bindSubmissionSession(ctx context.Context) context.Context {
	if _, bound := ctx.Value(submissionGenerationKey{}).(uint64); bound {
		return ctx
	}
	a.mu.Lock()
	generation := a.sessionGeneration
	a.mu.Unlock()
	return context.WithValue(ctx, submissionGenerationKey{}, generation)
}

func (a *Agent) checkSubmissionSession(ctx context.Context, s identity.Session) error {
	if ctx.Value(submissionGenerationKey{}) == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.checkSubmissionSessionLocked(ctx, s)
}

func (a *Agent) checkSubmissionSessionLocked(ctx context.Context, s identity.Session) error {
	generation, bound := ctx.Value(submissionGenerationKey{}).(uint64)
	current := a.creds.Session
	if bound && (a.submissionStopped.Load() || a.sessionGeneration != generation || current.User != s.User || current.Device != s.Device) {
		return errSubmissionIdentityChanged
	}
	return nil
}

func (a *Agent) checkCoordinatorSource(s identity.Session, record *sendRecord) error {
	if record.Coordinator != nil && record.Coordinator.SourceID != a.coordinatorSource(s) {
		return errors.New("coordinator submission belongs to a different enrollment")
	}
	return nil
}

// Called under a.mu for sign-in and session loss. Ordinary token renewal
// keeps the generation. The publisher drains retirement outside auth locks.
func (a *Agent) replaceEnrollment(next credentials) {
	s := a.creds.Session
	a.creds = next
	a.sessionGeneration++
	if s.User == "" {
		return
	}
	retired := coordinatorRetirement{account: key(s.User), source: a.coordinatorSource(s)}
	a.coordinatorMu.Lock()
	defer a.coordinatorMu.Unlock()
	if a.coordinatorRetired == nil {
		a.coordinatorRetired = make(map[coordinatorRetirement]time.Time)
	}
	a.coordinatorRetired[retired] = time.Now().UTC()
	select {
	case a.coordinatorWake <- struct{}{}:
	default:
	}
}

type coordinatorOperation struct {
	coordinatorOrigin
	SourceID    string               `json:"source_id"`
	SubmittedAt time.Time            `json:"submitted_at"`
	ObservedAt  time.Time            `json:"observed_at"`
	State       string               `json:"state"`
	Receipts    []coordinatorReceipt `json:"receipts"`
}

type coordinatorReceipt struct {
	ID          string    `json:"receipt_id"`
	State       string    `json:"state"`
	HandoffID   string    `json:"handoff_id,omitempty"`
	DeliveredAt time.Time `json:"delivered_at,omitzero"`
	AcceptedAt  time.Time `json:"accepted_at,omitzero"`
	VerifiedAt  time.Time `json:"verified_at,omitzero"`
}

func (a *Agent) coordinatorSource(s identity.Session) string {
	return key(a.cfg.Relay + "\x00" + s.User + "\x00" + s.Device)
}

func (a *Agent) newCoordinatorOperation(ctx context.Context, s identity.Session, record *sendRecord) *coordinatorOperation {
	origin, ok := ctx.Value(coordinatorOriginKey{}).(coordinatorOrigin)
	if !ok || record.Wire.ID != origin.submissionID() || len(record.Wire.Children) == 0 ||
		len(record.Audit) == 0 || record.Audit[0].Started.IsZero() {
		return nil
	}
	op := &coordinatorOperation{
		coordinatorOrigin: origin,
		SourceID:          a.coordinatorSource(s), SubmittedAt: record.Audit[0].Started,
		ObservedAt: time.Now().UTC(), State: "delivery_unknown",
	}
	for _, child := range record.Wire.Children {
		op.Receipts = append(op.Receipts, coordinatorReceipt{ID: child.ID, State: "delivery_unknown"})
	}
	return op
}

func (r coordinatorReceipt) terminal() bool {
	switch r.State {
	case "completed", "declined", "denied", "expired", "revoked", "rejected":
		return true
	}
	return false
}

// This runs only after the original envelope and pinned signer were checked.
// Relay-side closure can be authenticated without a peer result.
func (r *coordinatorReceipt) observe(child control.Child, value json.RawMessage, handoffTarget string) {
	state := child.Status
	switch state {
	case "completed", "declined":
		if len(child.Result) == 0 {
			state = "delivery_unknown"
		}
	case "pending", "processing", "denied", "expired", "revoked":
	default:
		state = "delivery_unknown"
	}
	if r.terminal() && r.State != state {
		return
	}
	r.State = state
	if state != "completed" {
		return
	}

	switch child.Action {
	case "agent.handoff", "agent.status", "agent.result":
	default:
		return
	}
	var result map[string]any
	if json.Unmarshal(value, &result) != nil {
		return
	}
	handoffID, _ := result["run"].(string)
	if !coordinatorReceiptID.MatchString(handoffID) || (r.HandoffID != "" && r.HandoffID != handoffID) {
		return
	}
	if child.Action == "agent.handoff" {
		if handoffID != r.ID || result["state"] != "delivered" {
			return
		}
		// The immutable initial handoff receipt proves delivery. The
		// receiving coordinator's later milestones have their own receipts.
		delete(result, "acceptedAt")
		delete(result, "verifiedAt")
	} else if handoffID != handoffTarget {
		return
	}
	milestones := handoffMilestones{r.DeliveredAt, r.AcceptedAt, r.VerifiedAt}
	milestones.observe(result)
	if !milestones[0].IsZero() {
		r.HandoffID = handoffID
	}
	r.DeliveredAt, r.AcceptedAt, r.VerifiedAt = milestones[0], milestones[1], milestones[2]
}

func (op *coordinatorOperation) withReceipts(receipts []coordinatorReceipt) *coordinatorOperation {
	if slices.Equal(op.Receipts, receipts) {
		return op
	}
	next := *op
	next.Receipts = receipts
	next.ObservedAt = time.Now().UTC()
	if !next.ObservedAt.After(op.ObservedAt) {
		next.ObservedAt = op.ObservedAt.Add(time.Nanosecond)
	}
	next.State = aggregateCoordinatorReceipts(receipts)
	return &next
}

func aggregateCoordinatorReceipts(receipts []coordinatorReceipt) string {
	queued, processing, completed, failed, revoked := false, false, false, false, false
	for _, receipt := range receipts {
		switch receipt.State {
		case "pending":
			queued = true
		case "processing":
			processing = true
		case "completed":
			completed = true
		case "revoked":
			revoked = true
		case "declined", "denied", "expired", "rejected":
			failed = true
		default:
			return "delivery_unknown"
		}
	}
	switch {
	case processing:
		return "processing"
	case queued:
		return "queued"
	case failed || revoked && completed:
		return "failed"
	case revoked:
		return "cancelled"
	case completed:
		return "completed"
	default:
		return "delivery_unknown"
	}
}

func (a *Agent) markCoordinatorReceipts(path string, record *sendRecord, state string) error {
	op := record.Coordinator
	if op == nil {
		return nil
	}
	if next := op.withUnresolvedState(state); next != op {
		updated := *record
		updated.Coordinator = next
		if err := a.saveSubmission(path, &updated); err != nil {
			return err
		}
		*record = updated
	}
	return nil
}

func (op *coordinatorOperation) withUnresolvedState(state string) *coordinatorOperation {
	receipts := slices.Clone(op.Receipts)
	for i := range receipts {
		if !receipts[i].terminal() {
			receipts[i].State = state
		}
	}
	return op.withReceipts(receipts)
}

func (a *Agent) saveSubmission(path string, record *sendRecord) error {
	if err := a.writeSubmission(path, record); err != nil {
		return err
	}
	if op := record.Coordinator; op != nil {
		a.queueCoordinatorOperation(path, op)
	}
	return nil
}

// The journal is the durable source. The queue holds immutable snapshots and
// coalesces concurrent observations without holding a journal gate during IPC.
func (a *Agent) queueCoordinatorOperation(path string, operation *coordinatorOperation) {
	if !filepath.IsAbs(a.cfg.CommanderSocket) {
		return
	}
	a.coordinatorMu.Lock()
	defer a.coordinatorMu.Unlock()
	if a.coordinatorPending == nil {
		a.coordinatorPending = make(map[string]*coordinatorOperation)
	}
	a.coordinatorPending[path] = operation
	select {
	case a.coordinatorWake <- struct{}{}:
	default:
	}
}

func (a *Agent) recoverCoordinatorOperations(ctx context.Context, cutoff time.Time) error {
	accounts, err := os.ReadDir(a.cfg.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var scanErr error
	for _, account := range accounts {
		if !account.IsDir() || !coordinatorSourceID.MatchString(account.Name()) {
			continue
		}
		err := a.invalidateCoordinatorOperations(ctx, coordinatorRetirement{account: account.Name()}, cutoff)
		scanErr = errors.Join(scanErr, err)
	}
	return scanErr
}

func (a *Agent) invalidateCoordinatorOperations(ctx context.Context, retired coordinatorRetirement, cutoff time.Time) error {
	dir := filepath.Join(a.cfg.Dir, retired.account, "submissions")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var scanErr error
	for _, entry := range entries {
		if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		unlock, err := a.lockSubmission(ctx, path)
		if err != nil {
			return errors.Join(scanErr, err)
		}
		record, readErr := readSendRecord(path)
		if op := record.Coordinator; readErr == nil && op != nil && (retired.source == "" || op.SourceID == retired.source) {
			if cutoff.IsZero() || !op.ObservedAt.After(cutoff) {
				err = a.markCoordinatorReceipts(path, &record, "delivery_unknown")
			}
			if err == nil {
				a.queueCoordinatorOperation(path, record.Coordinator)
			}
		}
		unlock()
		scanErr = errors.Join(scanErr, err)
	}
	return scanErr
}

func (a *Agent) recoverRetiredCoordinatorSources(ctx context.Context) {
	a.coordinatorMu.Lock()
	retired := make(map[coordinatorRetirement]time.Time, len(a.coordinatorRetired))
	for source, cutoff := range a.coordinatorRetired {
		retired[source] = cutoff
	}
	a.coordinatorMu.Unlock()
	for source, cutoff := range retired {
		if err := a.invalidateCoordinatorOperations(ctx, source, cutoff); err != nil {
			continue
		}
		a.coordinatorMu.Lock()
		if a.coordinatorRetired[source] == cutoff {
			delete(a.coordinatorRetired, source)
		}
		a.coordinatorMu.Unlock()
	}
}

func (a *Agent) coordinatorOperationsLoop(started time.Time) {
	client, closeIdle := commanderUnixClient(a.cfg.CommanderSocket)
	defer closeIdle()
	a.runCoordinatorOperations(started, client)
}

func (a *Agent) runCoordinatorOperations(started time.Time, client *http.Client) {
	a.recoverCoordinatorOperations(a.ctx, started)
	retry := time.NewTicker(5 * time.Second)
	defer retry.Stop()
	for {
		a.recoverRetiredCoordinatorSources(a.ctx)
		a.publishCoordinatorOperations(a.ctx, client)
		select {
		case <-a.ctx.Done():
			return
		case <-a.coordinatorWake:
		case <-retry.C:
		}
	}
}

func (a *Agent) publishCoordinatorOperations(ctx context.Context, client *http.Client) {
	a.coordinatorMu.Lock()
	type snapshot struct {
		path string
		op   *coordinatorOperation
	}
	pending := make([]snapshot, 0, len(a.coordinatorPending))
	for path, op := range a.coordinatorPending {
		pending = append(pending, snapshot{path, op})
	}
	a.coordinatorMu.Unlock()

	// Send recent transitions first.
	slices.SortFunc(pending, func(a, b snapshot) int {
		return cmp.Or(b.op.ObservedAt.Compare(a.op.ObservedAt), cmp.Compare(a.path, b.path))
	})
	for _, entry := range pending {
		path, op := entry.path, entry.op
		a.coordinatorMu.Lock()
		retired := a.coordinatorRetired[coordinatorRetirement{
			account: filepath.Base(filepath.Dir(filepath.Dir(path))), source: op.SourceID,
		}]
		a.coordinatorMu.Unlock()
		if !op.ObservedAt.After(retired) && slices.ContainsFunc(op.Receipts, func(receipt coordinatorReceipt) bool {
			return receipt.State == "pending" || receipt.State == "processing"
		}) {
			continue
		}
		raw, err := json.Marshal(op)
		if err != nil {
			continue
		}
		status, err := postCoordinatorOperation(ctx, client, raw)
		if err != nil {
			return
		}
		switch status {
		case http.StatusOK, http.StatusBadRequest, http.StatusForbidden, http.StatusConflict:
			a.coordinatorMu.Lock()
			if a.coordinatorPending[path] == op {
				delete(a.coordinatorPending, path)
			}
			a.coordinatorMu.Unlock()
		default:
			// An old or temporarily unavailable service can be upgraded
			// independently of the device.
			return
		}
	}
}

func postCoordinatorOperation(ctx context.Context, client *http.Client, raw []byte) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://commander/v1/network/coordinator-operation", bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

func commanderUnixClient(socket string) (*http.Client, func()) {
	return commanderUnixClientWithDial(socket, nil)
}

func commanderUnixClientWithDial(socket string, dial func(context.Context, string, string) (net.Conn, error)) (*http.Client, func()) {
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dial(ctx, "unix", socket)
	}}
	return &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}, transport.CloseIdleConnections
}

func firstCoordinatorRejection(err error) bool {
	var status statusError
	if errors.As(err, &status) {
		switch status.code {
		case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusGone, http.StatusUnprocessableEntity:
			return true
		}
	}
	return false
}
