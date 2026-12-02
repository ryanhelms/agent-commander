package device

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/devicekeys"
	"agentcommander.network/pilot/internal/identity"
)

var idPattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$")

func segment(id string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", errors.New("invalid identifier")
	}
	return url.PathEscape(id), nil
}
func proof(l control.Lease) map[string]any {
	return map[string]any{"session": l.Session, "generation": l.Generation}
}
func newID() string { var b [16]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }

type Target struct {
	Resource string          `json:"resource"`
	Action   string          `json:"action"`
	Payload  json.RawMessage `json:"payload"`
}
type Submit struct {
	ID            string   `json:"id"`
	Targets       []Target `json:"targets"`
	chat          *chatSentIntent
	chatRecipient *control.Resource // From this request's authenticated AC Chat lookup.
}
type outbound struct {
	ID       string              `json:"id"`
	Children []control.Addressed `json:"children"`
}
type sendRecord struct {
	Digest                    string
	Wire                      outbound
	Audit                     []AuditEntry                             `json:"audit,omitempty"`
	BuildChallenges           map[string]actions.DesktopBuildChallenge `json:"buildChallenges,omitempty"`
	HandoffRecovery           *handoffRecovery                         `json:"handoffRecovery,omitempty"`
	CoordinatorHandoffTargets map[string]string                        `json:"coordinatorCoordinatorHandoffTargets,omitempty"`
	Coordinator               *coordinatorOperation                    `json:"coordinator,omitempty"`
}

type submissionGate struct {
	token chan struct{}
	refs  int
}

// A journal belongs to one account and one submission. Its immutable intent
// and receipt projection stay ordered without waiting on other journals' I/O.
func (a *Agent) lockSubmission(ctx context.Context, path string) (func(), error) {
	a.submissionMu.Lock()
	if a.submissionGates == nil {
		a.submissionGates = make(map[string]*submissionGate)
	}
	gate := a.submissionGates[path]
	if gate == nil {
		gate = &submissionGate{token: make(chan struct{}, 1)}
		gate.token <- struct{}{}
		a.submissionGates[path] = gate
	}
	gate.refs++
	a.submissionMu.Unlock()
	unref := func() {
		a.submissionMu.Lock()
		gate.refs--
		if gate.refs == 0 {
			delete(a.submissionGates, path)
		}
		a.submissionMu.Unlock()
	}
	select {
	case <-ctx.Done():
		unref()
		return nil, ctx.Err()
	case <-gate.token:
		unlock := func() {
			gate.token <- struct{}{}
			unref()
		}
		// If cancellation and release became ready together, do not begin
		// journal or remote work on behalf of the canceled caller.
		if err := ctx.Err(); err != nil {
			unlock()
			return nil, err
		}
		return unlock, nil
	}
}

func (a *Agent) prepareSubmissionDir(dir string) error {
	a.submissionWrites.RLock()
	defer a.submissionWrites.RUnlock()
	if a.submissionStopped.Load() {
		return errSubmissionIdentityChanged
	}
	return privateDir(dir)
}

func (a *Agent) writeSubmission(path string, record *sendRecord) error {
	a.submissionWrites.RLock()
	defer a.submissionWrites.RUnlock()
	if a.submissionStopped.Load() {
		return errSubmissionIdentityChanged
	}
	return save(path, record)
}

func (a *Agent) submit(ctx context.Context, s identity.Session, in Submit) (any, error) {
	ctx = a.bindSubmissionSession(ctx)
	if !idPattern.MatchString(in.ID) || len(in.Targets) < 1 || len(in.Targets) > 32 {
		return nil, errors.New("supply a stable id and 1–32 targets")
	}
	dir := filepath.Join(a.cfg.Dir, key(s.User), "submissions")
	path := filepath.Join(dir, key(in.ID)+".json")
	lockStarted := time.Now()
	unlock, err := a.lockSubmission(ctx, path)
	if err != nil {
		return nil, err
	}
	lockAcquired := time.Now()
	defer unlock()
	if err := a.checkSubmissionSession(ctx, s); err != nil {
		return nil, err
	}
	if err := a.prepareSubmissionDir(dir); err != nil {
		return nil, err
	}
	var record sendRecord
	firstAttempt := false
	intent, e := json.Marshal(in)
	if e != nil {
		return nil, e
	}
	digest := key(string(intent))
	data, e := os.ReadFile(path)
	switch {
	case e == nil:
		if e = json.Unmarshal(data, &record); e != nil {
			return nil, e
		}
		if err := a.checkCoordinatorSource(s, &record); err != nil {
			return nil, err
		}
		if record.Digest != digest {
			return nil, errors.New("submission id already binds a different intent")
		}
		if record.HandoffRecovery != nil {
			traceSubmission(a, "submit_lock", record.Wire, lockStarted, lockAcquired, true)
			return a.refreshSubmission(ctx, s, path, &record)
		}
	case errors.Is(e, os.ErrNotExist):
		discoverStarted := time.Now()
		onlyHandoffs := !slices.ContainsFunc(in.Targets, func(t Target) bool { return t.Action != "agent.handoff" })
		retryReads := !slices.ContainsFunc(in.Targets, func(t Target) bool {
			return t.Action != "agent.handoff" && t.Action != actions.ChatAction && t.Action != actions.ChatFileAction
		})
		var resources []control.Resource
		discover := func(current identity.Session) error {
			var err error
			resources, err = a.resources(ctx, current)
			return err
		}
		var discoverErr error
		switch {
		case in.chatRecipient != nil:
			// AC Chat has already selected its paired device and action.
			// Pin the key normally and let submission recheck current grants.
			resources = []control.Resource{*in.chatRecipient}
		case retryReads:
			s, discoverErr = a.readWithRenewal(ctx, s, discover)
		default:
			discoverErr = discover(s)
		}
		discovered := time.Now()
		if discoverErr != nil {
			return nil, discoverErr
		}
		record = sendRecord{Digest: digest, Wire: outbound{ID: in.ID}}
		workspace := onlyHandoffs
		started := time.Now().UTC()
		for _, t := range in.Targets {
			expiry := started.Add(maxApprovalWait).Truncate(time.Microsecond)
			i := slices.IndexFunc(resources, func(r control.Resource) bool {
				return r.ID == t.Resource && r.Owner != s.User && slices.Contains(r.Actions, t.Action)
			})
			if i < 0 {
				return nil, errors.New("requested shared resource or capability unavailable")
			}
			r := resources[i]
			id := newID()
			pinStarted := time.Now()
			workspace = workspace && r.Workspace != ""
			var p devicekeys.Public
			lookup := func(current identity.Session) error {
				var err error
				p, err = a.pin(ctx, current, r.Owner, r.Device)
				return err
			}
			if retryReads {
				s, e = a.readWithRenewal(ctx, s, lookup)
			} else {
				e = lookup(s)
			}
			if t.Action == "agent.handoff" {
				a.traceHandoff("sender", "discover", id, in.ID, discoverStarted, discovered, true)
				a.traceHandoff("sender", "pin", id, in.ID, pinStarted, time.Now(), e == nil)
			}
			if e != nil {
				return nil, e
			}
			if _, coordinator := ctx.Value(coordinatorOriginKey{}).(coordinatorOrigin); coordinator &&
				(t.Action == "agent.status" || t.Action == "agent.result") {
				var target struct{ Run string }
				if json.Unmarshal(t.Payload, &target) == nil && coordinatorReceiptID.MatchString(target.Run) {
					if record.CoordinatorHandoffTargets == nil {
						record.CoordinatorHandoffTargets = make(map[string]string)
					}
					record.CoordinatorHandoffTargets[id] = target.Run
				}
			}
			if t.Action == "app.build" {
				challenge, err := actions.ParseDesktopBuildChallenge(t.Payload)
				if err != nil {
					return nil, err
				}
				now := time.Now().UTC()
				expiry = challenge.ExpiresAt().Truncate(time.Microsecond)
				if !challenge.FreshAt(now) || !expiry.After(now) {
					return nil, actions.ErrBuildRequestExpired
				}
				if record.BuildChallenges == nil {
					record.BuildChallenges = make(map[string]actions.DesktopBuildChallenge)
				}
				record.BuildChallenges[id] = challenge
			}
			h := devicekeys.Header{Sender: s.User, SenderDevice: s.Device, Recipient: r.Owner, RecipientDevice: r.Device, Operation: id, Resource: r.ID, Action: t.Action, Kind: "request", ExpiresAt: expiry}
			env, e := a.keys.Seal(p, h, t.Payload)
			if e != nil {
				return nil, e
			}
			record.Audit = append(record.Audit, AuditEntry{Request: id, Peer: r.Owner, Resource: r.ID, Action: t.Action, Started: started, Outcome: "pending"})
			record.Wire.Children = append(record.Wire.Children, control.Addressed{ID: id, Device: r.Device, Resource: r.ID, Action: t.Action, ExpiresAt: expiry, Envelope: env})
		}
		if workspace {
			record.HandoffRecovery = &handoffRecovery{Device: s.Device}
		}
		firstAttempt = true
		record.Coordinator = a.newCoordinatorOperation(ctx, s, &record)
		if err := a.checkSubmissionSession(ctx, s); err != nil {
			return nil, err
		}
		saveStarted := time.Now()
		e = a.saveSubmission(path, &record)
		traceSubmission(a, "journal", record.Wire, saveStarted, time.Now(), e == nil)
		if e != nil {
			return nil, e
		}
	default:
		return nil, e
	}
	if in.chat != nil {
		if err := a.storeChatSent(ctx, s, *in.chat); err != nil {
			return nil, err
		}
	}
	// A lost HTTP response can still mean the relay accepted these children.
	if record.pendingAudit() {
		a.updateRequesterAudit(s.User, in.ID, true)
	}
	traceSubmission(a, "submit_lock", record.Wire, lockStarted, lockAcquired, true)
	res, e := a.postSubmission(ctx, s, path, &record, firstAttempt)
	if e != nil {
		if record.HandoffRecovery != nil && recoverableHandoffError(e) {
			return a.reconcileHandoff(ctx, s, path, &record, e)
		}
		return nil, e
	}
	return a.projectSubmission(ctx, s, path, &record, res)
}

func (a *Agent) postSubmission(ctx context.Context, s identity.Session, path string, record *sendRecord, firstAttempt bool) (control.Submission, error) {
	var res control.Submission
	submitStarted := time.Now()
	e := a.remote(ctx, s, "POST", "/v1/submissions", record.Wire, &res)
	traceSubmission(a, "submit_roundtrip", record.Wire, submitStarted, time.Now(), e == nil)
	if err := a.checkSubmissionSession(ctx, s); err != nil {
		return res, err
	}
	if e != nil {
		if op := record.Coordinator; op != nil && op.SourceID == a.coordinatorSource(s) {
			state := "delivery_unknown"
			// A refusal on replay cannot settle the original submission.
			if firstAttempt && firstCoordinatorRejection(e) {
				state = "rejected"
			}
			a.markCoordinatorReceipts(path, record, state)
		}
		var rejected statusError
		if errors.As(e, &rejected) && rejected.code >= 400 && rejected.code < 500 &&
			(record.HandoffRecovery == nil || !recoverableHandoffError(e)) {
			for i := range record.Audit {
				entry := &record.Audit[i]
				if entry.Outcome != "pending" {
					continue
				}
				entry.Outcome = "failed"
				if rejected.code == http.StatusForbidden {
					entry.Outcome = "denied"
				}
				entry.Ended, entry.Summary = time.Now().UTC(), rejected.message
			}
			if err := a.writeSubmission(path, record); err != nil {
				return res, err
			}
			a.updateRequesterAudit(s.User, record.Wire.ID, false)
		}
		return res, e
	}
	return res, nil
}
func header(c control.Child, kind string) devicekeys.Header {
	h := devicekeys.Header{Sender: c.Sender, SenderDevice: c.SenderDevice, Recipient: c.Owner, RecipientDevice: c.Device, Operation: c.ID, Resource: c.Resource, Action: c.Action, Kind: kind, ExpiresAt: c.ExpiresAt}
	if kind == "result" {
		h.Sender, h.Recipient = h.Recipient, h.Sender
		h.SenderDevice, h.RecipientDevice = h.RecipientDevice, h.SenderDevice
	}
	return h
}
func (a *Agent) markCoordinatorRefreshUnknown(s identity.Session, path string, record *sendRecord) {
	if op := record.Coordinator; op != nil && op.SourceID == a.coordinatorSource(s) {
		a.markCoordinatorReceipts(path, record, "delivery_unknown")
	}
}

func (a *Agent) projectSubmission(ctx context.Context, s identity.Session, path string, record *sendRecord, sub control.Submission) (_ any, err error) {
	if err := a.checkSubmissionSession(ctx, s); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			a.markCoordinatorRefreshUnknown(s, path, record)
		}
	}()
	sent := record.Wire
	updated := *record
	updated.Audit = slices.Clone(record.Audit)
	var changed bool
	if sub.ID != sent.ID || len(sub.Children) != len(sent.Children) {
		return nil, errors.New("receipt recipient set changed")
	}
	expected := make(map[string]control.Addressed, len(sent.Children))
	for _, target := range sent.Children {
		expected[target.ID] = target
	}
	op := record.Coordinator
	if op == nil {
		// An older scoped journal can acquire its owner binding only when
		// an attested coordinator reads a matching authenticated receipt.
		op = a.newCoordinatorOperation(ctx, s, record)
	}
	var receipts []coordinatorReceipt
	if op != nil && op.SourceID == a.coordinatorSource(s) {
		receipts = slices.Clone(op.Receipts)
	}
	out := []map[string]any{}
	for _, c := range sub.Children {
		target, found := expected[c.ID]
		if !found || c.Parent != sub.ID || c.Sender != s.User || c.SenderDevice != s.Device ||
			c.Device != target.Device || c.Resource != target.Resource || c.Action != target.Action ||
			!c.ExpiresAt.Equal(target.ExpiresAt) || !bytes.Equal(c.Envelope, target.Envelope) {
			return nil, errors.New("receipt does not match the original submission")
		}
		delete(expected, c.ID)
		a.mu.Lock()
		peer, pinned := a.policy.Pins[c.Device]
		a.mu.Unlock()
		if !pinned || peer.User != c.Owner {
			return nil, errors.New("receipt sender differs from the pinned device")
		}
		row := map[string]any{"id": c.ID, "peer": c.Owner, "resource": c.Resource, "action": c.Action, "status": c.Status}
		effective := c
		challenge, hasChallenge := record.BuildChallenges[c.ID]
		now := time.Now().UTC()
		if c.Action == "app.build" && hasChallenge && !now.Before(challenge.ExpiresAt()) && len(c.Result) == 0 &&
			(c.Status == "pending" || c.Status == "processing" || c.Status == "expired") {
			// A claimed request can remain at the relay during a disconnect.
			// This is local timeout evidence, not a signed peer outcome.
			row["status"], row["buildEvidence"] = "expired", "expired"
			effective.Status = "expired"
		}
		if c.Action == "app.build" && c.Status == "completed" {
			row["buildEvidence"] = "invalid"
		}
		var value json.RawMessage
		if len(c.Result) > 0 {
			r, e := a.keys.Open(peer, header(c, "result"), c.Result)
			if e != nil {
				return nil, e
			}
			var signed struct {
				Status string          `json:"status"`
				Value  json.RawMessage `json:"value"`
			}
			if e = json.Unmarshal(r, &signed); e != nil || signed.Status != c.Status {
				return nil, errors.New("receipt status does not match signed outcome")
			}
			value = signed.Value
			if c.Action == "app.build" && c.Status == "completed" {
				proof := challenge.ProofState(value, now)
				row["buildEvidence"] = proof
				switch proof {
				case "verified":
					row["result"] = value
				case "invalid":
					value = nil
				}
			} else {
				row["result"] = value
			}
		}
		// A valid historical proof still settles the receipt, but cannot
		// supply a current build sample. Invalid proof supplies neither.
		if row["buildEvidence"] == "invalid" {
			effective.Status = "delivery_unknown"
		}
		for i := range receipts {
			if receipts[i].ID == c.ID {
				receipts[i].observe(effective, value, record.CoordinatorHandoffTargets[c.ID])
				break
			}
		}
		if updated.updateAudit(c, value) {
			changed = true
		}
		out = append(out, row)
	}
	if recovery := updated.HandoffRecovery; recovery != nil && !recovery.Confirmed {
		next := *recovery
		next.Confirmed = true
		updated.HandoffRecovery = &next
		changed = true
	}
	if receipts != nil {
		updated.Coordinator = op.withReceipts(receipts)
		changed = changed || updated.Coordinator != record.Coordinator
	}
	if err := a.checkSubmissionSession(ctx, s); err != nil {
		return nil, err
	}
	if changed {
		if err := a.saveSubmission(path, &updated); err != nil {
			return nil, err
		}
		*record = updated
	}
	a.updateRequesterAudit(s.User, sub.ID, record.pendingAudit())
	return map[string]any{"id": sub.ID, "children": out}, a.checkSubmissionSession(ctx, s)
}

var errUnknownSubmission = errors.New("unknown coordinator submission")

func (a *Agent) receipt(ctx context.Context, s identity.Session, id string) (any, error) {
	ctx = a.bindSubmissionSession(ctx)
	path := filepath.Join(a.cfg.Dir, key(s.User), "submissions", key(id)+".json")
	started := time.Now()
	unlock, err := a.lockSubmission(ctx, path)
	if err != nil {
		return nil, err
	}
	acquired := time.Now()
	defer unlock()
	if err := a.checkSubmissionSession(ctx, s); err != nil {
		return nil, err
	}
	record, e := readSendRecord(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil, errUnknownSubmission
	}
	if e != nil {
		return nil, e
	}
	traceSubmission(a, "receipt_lock", record.Wire, started, acquired, true)
	return a.refreshSubmission(ctx, s, path, &record)
}

// Callers hold this journal's gate so an older receipt cannot replace a newer
// audit outcome.
func (a *Agent) refreshSubmission(ctx context.Context, s identity.Session, path string, record *sendRecord) (any, error) {
	ctx = a.bindSubmissionSession(ctx)
	if err := a.checkSubmissionSession(ctx, s); err != nil {
		return nil, err
	}
	if err := a.checkCoordinatorSource(s, record); err != nil {
		return nil, err
	}
	if record.HandoffRecovery != nil {
		return a.reconcileHandoff(ctx, s, path, record, nil)
	}
	part, e := segment(record.Wire.ID)
	if e != nil {
		return nil, e
	}
	var res control.Submission
	started := time.Now()
	e = a.remote(ctx, s, "GET", "/v1/submissions/"+part, nil, &res)
	traceSubmission(a, "receipt_fetch", record.Wire, started, time.Now(), e == nil)
	if e != nil {
		if err := a.checkSubmissionSession(ctx, s); err != nil {
			return nil, err
		}
		a.markCoordinatorRefreshUnknown(s, path, record)
		return nil, e
	}
	return a.projectSubmission(ctx, s, path, record, res)
}
func wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
func (a *Agent) receiveLoop() {
	var retry backoff
	for a.ctx.Err() == nil {
		s, e := a.getSession(a.ctx)
		if e != nil {
			if errors.Is(e, errNotSignedIn) {
				// Local check only: wait for a sign-in.
				retry.reset()
				if !a.pause(a.ctx, "receive", time.Second) {
					return
				}
				continue
			}
			a.noteSessionProblem(s.User, e)
			if !a.pause(a.ctx, "receive", retryDelay(e, &retry)) {
				return
			}
			continue
		}
		var l control.Lease
		e = a.recoverManagedChatPolicy(a.ctx, s)
		if e == nil {
			e = a.remote(a.ctx, s, "POST", "/v1/session", nil, &l)
		}
		if e == nil {
			e = a.remote(a.ctx, s, "PUT", "/v1/session", proof(l), &l)
		}
		opened := time.Now()
		if e == nil {
			a.logger().Info("session_open", "generation", l.Generation)
			e = a.connected(a.ctx, s, l)
			a.logger().Info("session_drop", "err", errText(e), "duration_ms", time.Since(opened).Milliseconds())
			// A session that held counts as recovery; one that drops at
			// once keeps backing off.
			if time.Since(opened) > retryMax {
				retry.reset()
			}
		} else if a.ctx.Err() == nil {
			a.logger().Warn("session_open_failed", "err", errText(e))
		}
		a.mu.Lock()
		if a.creds.Session.User == s.User {
			a.lease = control.Lease{}
		}
		a.mu.Unlock()
		if a.ctx.Err() != nil {
			return
		}
		a.noteSessionProblem(s.User, e)
		if !a.pause(a.ctx, "receive", retryDelay(e, &retry)) {
			return
		}
	}
}

// errText renders an error for the network log and the tray. Request URLs
// lose their query and fragment: inbox and session routes carry lease
// identifiers there.
func errText(e error) string {
	if e == nil {
		return ""
	}
	text := e.Error()
	for err := e; err != nil; {
		var ue *url.Error
		if !errors.As(err, &ue) {
			break
		}
		if u, perr := url.Parse(ue.URL); perr == nil && (u.RawQuery != "" || u.Fragment != "") {
			u.RawQuery, u.Fragment, u.ForceQuery = "", "", false
			text = strings.ReplaceAll(text, ue.URL, u.String())
		}
		err = ue.Err
	}
	return text
}
func (a *Agent) connected(parent context.Context, who identity.Session, l control.Lease) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	a.mu.Lock()
	if a.creds.Session.User != who.User {
		a.mu.Unlock()
		return errors.New("session changed")
	}
	a.lease = l
	a.sessionStop = cancel
	a.problem = ""
	a.mu.Unlock()
	go a.syncCoordinatorInboxes(ctx, who, l)
	go a.syncWorkspaceHandoffs(ctx, who, l)
	go a.syncChatUploads(ctx, who)
	go func() {
		defer cancel()
		for wait(ctx, 15*time.Second) {
			s, e := a.getSession(ctx)
			if e != nil || s.User != who.User {
				return
			}
			var next control.Lease
			if a.remote(ctx, s, "PUT", "/v1/session", proof(l), &next) != nil {
				return
			}
			a.mu.Lock()
			if a.lease.Session == l.Session {
				a.lease = next
			}
			a.mu.Unlock()
		}
	}()
	path := "/v1/inbox?wait=10&generation=" + strconv.FormatInt(l.Generation, 10) + "&session=" + url.QueryEscape(l.Session)
	for ctx.Err() == nil {
		s, e := a.getSession(ctx)
		if e != nil {
			return e
		}
		if s.User != who.User {
			return errors.New("device session changed")
		}
		if e = a.flushReceipts(ctx, s, l); e != nil {
			return e
		}
		var inbox struct{ Children []control.Child }
		poll := path
		a.mu.Lock()
		offersWorkspace := slices.ContainsFunc(a.policy.Resources, func(resource actions.Resource) bool { return resource.Workspace != "" })
		a.mu.Unlock()
		if offersWorkspace {
			poll += "&workspace=1"
		}
		if e = a.remote(ctx, s, "GET", poll, nil, &inbox); e != nil {
			return e
		}
		polled := time.Now()
		for _, c := range inbox.Children {
			if c.Action == "agent.handoff" {
				// The inbox request can start before this handoff was submitted.
				a.traceHandoff("recipient", "inbox_received", c.ID, c.Parent, polled, polled, true)
			}
			if e = a.deliver(ctx, s, l, c); e != nil {
				return e
			}
		}
	}
	return ctx.Err()
}

type ack struct {
	ID      string
	Status  string
	Result  json.RawMessage
	Handoff bool `json:"handoff,omitempty"`
}

func (a *Agent) ackDir(user string) string {
	return filepath.Join(a.cfg.Dir, key(user), "pending-receipts")
}
func (a *Agent) flushReceipts(ctx context.Context, s identity.Session, l control.Lease) error {
	a.receiptMu.Lock()
	defer a.receiptMu.Unlock()
	dir := a.ackDir(s.User)
	entries, e := os.ReadDir(dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		var r ack
		if e = json.Unmarshal(b, &r); e != nil {
			return e
		}
		id, e := segment(r.ID)
		if e != nil {
			return e
		}
		msg := proof(l)
		msg["status"] = r.Status
		msg["result"] = r.Result
		started := time.Now()
		e = a.remote(ctx, s, "PUT", "/v1/children/"+id+"/receipt", msg, nil)
		if r.Handoff {
			a.traceHandoff("recipient", "receipt_roundtrip", r.ID, "", started, time.Now(), e == nil)
		}
		if e != nil {
			return e
		}
		if e = os.Remove(path); e != nil {
			return e
		}
	}
	return nil
}
func (a *Agent) deliver(ctx context.Context, s identity.Session, l control.Lease, c control.Child) error {
	id, e := segment(c.ID)
	if e != nil || c.Owner != s.User || c.Device != s.Device {
		return errors.New("inbox operation addressed to different device")
	}
	pinStarted := time.Now()
	peer, e := a.pin(ctx, s, c.Sender, c.SenderDevice)
	if c.Action == "agent.handoff" {
		a.traceHandoff("recipient", "pin", c.ID, c.Parent, pinStarted, time.Now(), e == nil)
	}
	if e != nil {
		var failure identity.HTTPError
		if errors.As(e, &failure) && failure.Status == http.StatusNotFound {
			// A stale inbox snapshot can outlive a revoked device or friendship.
			// Their pending children are closed by policy without consuming a use.
			return nil
		}
		return e
	}
	payload, verify := a.keys.Open(peer, header(c, "request"), c.Envelope)
	var claim struct {
		Claimed       bool
		Child         struct{ ID, GrantGroup string }
		ChatFileDebit *control.ChatFileDebit
	}
	claimStarted := time.Now()
	e = a.remote(ctx, s, "POST", "/v1/children/"+id+"/claim", proof(l), &claim)
	if c.Action == "agent.handoff" {
		a.traceHandoff("recipient", "claim_roundtrip", c.ID, c.Parent, claimStarted, time.Now(), e == nil && claim.Claimed)
	}
	if e != nil {
		return e
	}
	if !claim.Claimed {
		return nil
	}
	c.GrantGroup = claim.Child.GrantGroup
	p := claimedRequest{child: c, payload: payload, peer: peer, arrived: time.Now().UTC()}
	if claim.Child.ID == c.ID {
		p.chatFileDebit = claim.ChatFileDebit
	}
	if verify == nil && c.Action == "app.build" {
		challenge, err := actions.ParseDesktopBuildChallenge(payload)
		if err != nil {
			return a.finish(ctx, s, l, p, nil, actions.FailureCode(err), "")
		}
		if !challenge.FreshAt(p.arrived) || !p.arrived.Before(challenge.ExpiresAt()) {
			return a.finish(ctx, s, l, p, nil, actions.FailureCode(actions.ErrBuildRequestExpired), "")
		}
		p.buildExpires = challenge.ExpiresAt()
	}
	workspace := c.Action == "agent.handoff" && slices.ContainsFunc(a.localConfig(s).Resources, func(r actions.Resource) bool {
		return r.ID == c.Resource && r.Workspace != ""
	})
	if verify == nil && !workspace && a.needsApproval(c) {
		req := actions.Request{ID: c.ID, Peer: c.Sender, Group: c.GrantGroup, Resource: c.Resource, Action: c.Action, Payload: payload}
		if errors.Is(actions.CheckBudget(a.localConfig(s), req), actions.ErrBudgetExhausted) {
			return a.finish(ctx, s, l, p, nil, "budget_exhausted", "")
		}
		a.queueApproval(p)
		return nil
	}
	return a.finish(ctx, s, l, p, verify, "", "")
}

// finish runs a claimed request (unless denial is set), seals the result and
// queues its receipt.
func (a *Agent) finish(ctx context.Context, s identity.Session, l control.Lease, p claimedRequest, verify error, denial, reason string) error {
	c := p.child
	actionErr := actions.ErrInvalid
	var result json.RawMessage
	var e error
	if verify == nil && denial == "" {
		deadline := c.ExpiresAt
		if !p.buildExpires.IsZero() && p.buildExpires.Before(deadline) {
			deadline = p.buildExpires
		}
		task, cancel := context.WithDeadline(ctx, deadline)
		started := time.Now()
		cfg := a.localConfig(s)
		useChatFileDebit(cfg.Grants, c, p.chatFileDebit)
		if grant, allowed := a.friendChatGrant(s, c); allowed {
			cfg.Grants = append(cfg.Grants, grant)
		}
		result, actionErr = actions.Execute(task, cfg, actions.Request{ID: c.ID, Peer: c.Sender, Group: c.GrantGroup, Resource: c.Resource, Action: c.Action, Payload: p.payload, Deadline: c.ExpiresAt})
		if c.Action == "agent.handoff" {
			a.traceHandoff("recipient", "local_delivery", c.ID, c.Parent, started, time.Now(), actionErr == nil)
		}
		cancel()
	}
	status := "completed"
	if denial == "" && actionErr != nil {
		denial, reason = actions.FailureCode(actionErr), actions.FailureReason(actionErr)
	}
	if denial != "" {
		status = "declined"
		if errors.Is(actionErr, actions.ErrUncertain) {
			status = "uncertain"
		}
		failure := map[string]string{"code": denial}
		if reason != "" {
			failure["reason"] = reason
		}
		result, e = json.Marshal(failure)
		if e != nil {
			return e
		}
	} else if len(result) == 0 {
		result = json.RawMessage("null")
	}
	entry := AuditEntry{Recipient: s.User, Unverified: verify != nil, Request: c.ID, Peer: c.Sender, Resource: c.Resource, Action: c.Action, Started: p.arrived, Ended: time.Now().UTC(),
		Outcome: auditOutcome(status, result), Tokens: actions.ResultTokens(result), Summary: summarize(result)}
	if e := a.record(entry); e != nil {
		return e
	}
	signed, e := json.Marshal(map[string]any{"status": status, "value": result})
	if e != nil {
		return e
	}
	sealed, e := a.keys.Seal(p.peer, header(c, "result"), signed)
	if e != nil {
		return e
	}
	dir := a.ackDir(s.User)
	if e = privateDir(dir); e != nil {
		return e
	}
	started := time.Now()
	e = save(filepath.Join(dir, key(c.ID)+".json"), ack{ID: c.ID, Status: status, Result: sealed, Handoff: c.Action == "agent.handoff"})
	if c.Action == "agent.handoff" {
		a.traceHandoff("recipient", "receipt_journal", c.ID, c.Parent, started, time.Now(), e == nil)
	}
	if e != nil {
		return e
	}
	return a.flushReceipts(ctx, s, l)
}

func (a *Agent) syncWorkspaceHandoffs(ctx context.Context, who identity.Session, lease control.Lease) {
	for ctx.Err() == nil {
		session, err := a.getSession(ctx)
		if err != nil || session.User != who.User || session.Device != who.Device {
			return
		}
		cfg := a.localConfig(session)
		if a.handoffTraceEnabled() {
			cfg.WorkspaceMilestone = func(child, stage string, deliveredAt, at time.Time) {
				a.traceHandoff("recipient", stage, child, "", deliveredAt, at, true)
			}
		}
		actions.ProcessWorkspaceHandoffs(ctx, cfg, func(ctx context.Context, id string) (bool, error) {
			var admission struct{ Ready, Allowed bool }
			started := time.Now()
			err := a.remote(ctx, session, "POST", "/v1/children/"+url.PathEscape(id)+"/workspace-admission", proof(lease), &admission)
			a.traceHandoff("recipient", "admission_roundtrip", id, "", started, time.Now(), err == nil && admission.Ready && admission.Allowed)
			if err == nil && !admission.Ready {
				err = errors.New("workspace delivery receipt is not ready")
			}
			return admission.Allowed, err
		})
		a.renewChatPairing(ctx, session)
		a.advertiseChatTopics(ctx, session)
		a.syncAutomaticFriendChat(ctx, session, lease)
		a.syncManagedChat(ctx, session, lease)
		if !wait(ctx, 500*time.Millisecond) {
			return
		}
	}
}
