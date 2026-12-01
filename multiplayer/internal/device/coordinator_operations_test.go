package device

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/devicekeys"
)

func TestCoordinatorOperationBuildEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, evidence, receipt, aggregate string
		aged, unsigned                     bool
	}{
		{"wrong nonce", "invalid", "delivery_unknown", "delivery_unknown", false, false},
		{"malformed proof", "invalid", "delivery_unknown", "delivery_unknown", false, false},
		{"aged invalid proof", "invalid", "delivery_unknown", "delivery_unknown", true, false},
		{"aged authentic proof", "expired", "completed", "completed", true, false},
		{"local timeout", "expired", "expired", "failed", true, true},
		{"fresh proof", "verified", "completed", "completed", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			issued := now.Add(-time.Second)
			if tc.aged {
				issued = now.Add(-2 * time.Minute)
			}
			challenge := actions.DesktopBuildChallenge{Nonce: strings.Repeat("a", 32), IssuedAt: issued}
			localKeys, local := makeDevicePeer(t, "local")
			remoteKeys, remote := makeDevicePeer(t, "remote")
			a := &Agent{keys: localKeys, policy: localPolicy{Pins: map[string]devicekeys.Public{remote.Device: remote}}}
			origin := coordinatorOrigin{RunID: "r", WorkerID: "w", OperationID: "build"}
			ctx := context.WithValue(t.Context(), coordinatorOriginKey{}, origin)
			addressed := control.Addressed{ID: strings.Repeat("b", 32), Device: remote.Device, Resource: "resource",
				Action: "app.build", ExpiresAt: now.Add(time.Hour)}
			child := control.Child{Addressed: addressed, Parent: origin.submissionID(), Status: "processing",
				Sender: local.User, SenderDevice: local.Device, Owner: remote.User}
			s := a.creds.Session
			s.User, s.Device = local.User, local.Device
			a.creds.Session = s
			record := sendRecord{
				Wire:            outbound{ID: child.Parent, Children: []control.Addressed{addressed}},
				Audit:           []AuditEntry{{Request: child.ID, Started: issued, Outcome: "pending"}},
				BuildChallenges: map[string]actions.DesktopBuildChallenge{child.ID: challenge},
			}
			if !tc.unsigned {
				child.Status = "completed"
				proof := map[string]any{
					"nonce": challenge.Nonce, "observedAt": issued, "revision": strings.Repeat("a", 40),
					"version": "0.1.0", "tree": "clean", "startedAt": issued.Add(-time.Minute),
					"launchId": "12345678-1234-4000-8000-123456789abc",
				}
				if tc.name == "wrong nonce" || tc.name == "aged invalid proof" {
					proof["nonce"] = strings.Repeat("c", 32)
				}
				if tc.name == "malformed proof" {
					proof["observedAt"] = false
				}
				signed, err := json.Marshal(map[string]any{"status": child.Status, "value": proof})
				if err != nil {
					t.Fatal(err)
				}
				child.Result, err = remoteKeys.Seal(local, header(child, "result"), signed)
				if err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(t.TempDir(), "operation.json")
			record.Coordinator = a.newCoordinatorOperation(ctx, s, &record)
			if err := a.saveSubmission(path, &record); err != nil {
				t.Fatal(err)
			}
			res, err := a.projectSubmission(ctx, s, path, &record, control.Submission{ID: child.Parent, Children: []control.Child{child}})
			if err != nil {
				t.Fatal(err)
			}
			row := firstRow(res)
			if row["buildEvidence"] != tc.evidence || (row["result"] != nil) != (tc.evidence == "verified") {
				t.Fatalf("build reply: %+v", row)
			}
			saved, err := readSendRecord(path)
			if err != nil || saved.Coordinator.State != tc.aggregate || saved.Coordinator.Receipts[0].State != tc.receipt {
				t.Fatalf("durable build receipt: %+v, %v", saved.Coordinator, err)
			}
		})
	}
}

func TestCoordinatorOperationRetiresSourceWithoutRestart(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		name := "signout"
		if terminal {
			name = "terminal refresh"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			a := newRequester(t, []control.Resource{{ID: "shared", Actions: []string{"agent.status"}}}, false,
				func(control.Child, json.RawMessage) any { return struct{}{} })
			a.cfg.CommanderSocket = filepath.Join(a.cfg.Dir, "service.sock")
			secrets, err := devicekeys.Directory(filepath.Join(a.cfg.Dir, "credentials"))
			if err != nil {
				t.Fatal(err)
			}
			a.cfg.Secrets = secrets
			a.creds.Keys = a.keys
			a.creds.Session.RefreshToken = "old"
			a.ctx = ctx
			a.coordinatorWake = make(chan struct{}, 1)
			relay := a.http.Transport.(relayTransport)
			blocked, release := make(chan struct{}), make(chan struct{})
			liveOrigin := coordinatorOrigin{RunID: "r", WorkerID: "w", OperationID: "live"}
			a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/auth/signout" {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				if r.URL.Path == "/v1/auth/refresh" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/"+liveOrigin.submissionID()) {
					close(blocked)
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
				relay.ServeHTTP(w, r)
			})}
			s, generation, err := a.sessionForRequest(ctx)
			if err != nil {
				t.Fatal(err)
			}
			operation := func(id string) (context.Context, Submit) {
				origin := coordinatorOrigin{RunID: "r", WorkerID: "w", OperationID: id}
				bound := context.WithValue(ctx, submissionGenerationKey{}, generation)
				return context.WithValue(bound, coordinatorOriginKey{}, origin), Submit{
					ID: origin.submissionID(), Targets: []Target{{Resource: "shared", Action: "agent.status", Payload: json.RawMessage(`{}`)}},
				}
			}
			doneCtx, done := operation("terminal")
			liveCtx, live := operation("live")
			published := make(chan coordinatorOperation, 16)
			client := &http.Client{Transport: relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var op coordinatorOperation
				if err := json.NewDecoder(r.Body).Decode(&op); err != nil {
					http.Error(w, "invalid update", http.StatusBadRequest)
					return
				}
				published <- op
			})}}
			publisherDone := make(chan struct{})
			go func() {
				defer close(publisherDone)
				a.runCoordinatorOperations(time.Now().UTC(), client)
			}()
			defer func() {
				cancel()
				<-publisherDone
			}()
			if _, err := a.submit(doneCtx, s, done); err != nil {
				t.Fatal(err)
			}
			if _, err := a.receipt(doneCtx, s, done.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := a.submit(liveCtx, s, live); err != nil {
				t.Fatal(err)
			}
			await := func(id, state string) {
				t.Helper()
				for {
					select {
					case op := <-published:
						if op.OperationID == id && op.State == state {
							return
						}
					case <-ctx.Done():
						t.Fatalf("missing %s publication for %s", state, id)
					}
				}
			}
			await("live", "processing")
			oldRead := make(chan error, 1)
			go func() {
				_, err := a.receipt(liveCtx, s, live.ID)
				oldRead <- err
			}()
			select {
			case <-blocked:
			case <-ctx.Done():
				t.Fatal("receipt never reached relay")
			}
			if terminal {
				_, err := a.renewRejectedSession(ctx, s)
				var failed *refreshError
				if !errors.As(err, &failed) || !failed.terminal {
					t.Fatalf("refresh was not terminal: %v", err)
				}
			} else if err := a.signout(ctx); err != nil {
				t.Fatal(err)
			}
			// The same enrollment can sign in again before the old read returns.
			a.mu.Lock()
			next := a.creds
			next.Session = s
			a.replaceEnrollment(next)
			generation = a.sessionGeneration
			a.mu.Unlock()

			freshCtx, fresh := operation("new-generation")
			if _, err := a.submit(freshCtx, s, fresh); err != nil {
				t.Fatal(err)
			}
			close(release)
			if err := <-oldRead; !errors.Is(err, errSubmissionIdentityChanged) {
				t.Fatalf("old-generation read survived rebind: %v", err)
			}
			if _, err := a.submit(liveCtx, s, live); !errors.Is(err, errSubmissionIdentityChanged) {
				t.Fatalf("old-generation submit survived rebind: %v", err)
			}
			await("live", "delivery_unknown")
			for id, want := range map[string]string{live.ID: "delivery_unknown", done.ID: "completed", fresh.ID: "processing"} {
				path := filepath.Join(a.cfg.Dir, key(s.User), "submissions", key(id)+".json")
				record, err := readSendRecord(path)
				if err != nil || record.Coordinator.State != want {
					t.Fatalf("retired source journal: %+v %v", record.Coordinator, err)
				}
			}
			a.mu.Lock()
			next.Session.Device = "other-enrollment"
			a.replaceEnrollment(next)
			a.mu.Unlock()
			if _, err := a.submit(ctx, next.Session, live); err == nil || !strings.Contains(err.Error(), "different enrollment") {
				t.Fatalf("scoped submit reused another enrollment's ID: %v", err)
			}
			if _, err := a.receipt(ctx, next.Session, live.ID); err == nil || !strings.Contains(err.Error(), "different enrollment") {
				t.Fatalf("scoped receipt reused another enrollment's ID: %v", err)
			}
		})
	}
}

func TestCoordinatorOperationPreservesSignedHandoffEvidence(t *testing.T) {
	const delivered = "2026-11-28T18:00:00Z"
	const accepted = "2026-11-28T18:01:00Z"
	const verified = "2026-11-28T18:02:00Z"
	a := newRequester(t, []control.Resource{{ID: "shared", Actions: []string{"agent.handoff", "agent.status"}}}, false,
		func(c control.Child, payload json.RawMessage) any {
			if c.Action == "agent.handoff" {
				return map[string]any{"run": c.ID, "state": "delivered", "deliveredAt": delivered, "acceptedAt": accepted, "verifiedAt": verified}
			}
			var target struct{ Run string }
			if err := json.Unmarshal(payload, &target); err != nil {
				t.Fatal(err)
			}
			return map[string]any{"run": target.Run, "deliveredAt": delivered, "acceptedAt": accepted, "verifiedAt": verified}
		})
	a.cfg.CommanderSocket = filepath.Join(a.cfg.Dir, "service.sock")
	session := a.creds.Session
	origin := coordinatorOrigin{RunID: "run", WorkerID: "worker", OperationID: "public-id"}
	ctx := context.WithValue(t.Context(), coordinatorOriginKey{}, origin)
	intent := recoveryIntent()
	intent.ID = key("run\x00worker\x00public-id")
	path := filepath.Join(a.cfg.Dir, key(session.User), "submissions", key(intent.ID)+".json")
	load := func() *coordinatorOperation {
		t.Helper()
		r, err := readSendRecord(path)
		if err != nil || r.Coordinator == nil {
			t.Fatalf("read saved operation: %+v %v", r.Coordinator, err)
		}
		return r.Coordinator
	}

	if _, err := a.submit(ctx, session, intent); err != nil {
		t.Fatal(err)
	}
	first := load()
	if first.State != "processing" || first.OperationID != origin.OperationID || first.SourceID != a.coordinatorSource(session) {
		t.Fatalf("unexpected originating operation: %+v", first)
	}
	// Device recovery restores the journal before any relay connection.
	restarted := &Agent{cfg: a.cfg}
	restarted.recoverCoordinatorOperations(t.Context(), time.Now())
	if op := load(); op.State != "delivery_unknown" || op.Receipts[0].ID != first.Receipts[0].ID ||
		!op.SubmittedAt.Equal(first.SubmittedAt) || op.SourceID != first.SourceID {
		t.Fatalf("restart discarded the original binding: %+v", op)
	}
	relay := a.http.Transport.(relayTransport)
	a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		fromRelay := httptest.NewRecorder()
		relay.ServeHTTP(fromRelay, req)
		var submission control.Submission
		if err := json.Unmarshal(fromRelay.Body.Bytes(), &submission); err != nil {
			t.Fatal(err)
		}
		submission.Children[0].Result = nil
		_ = json.NewEncoder(w).Encode(submission)
	})}
	if res, err := a.receipt(ctx, session, intent.ID); err != nil || firstRow(res)["status"] != "completed" {
		t.Fatalf("existing receipt response changed: %v, %v", res, err)
	}
	if op := load(); op.State != "delivery_unknown" || !op.Receipts[0].DeliveredAt.IsZero() {
		t.Fatalf("unsigned completion became proof: %+v", op)
	}

	a.http.Transport = relay
	if res, err := a.receipt(ctx, session, intent.ID); err != nil || firstRow(res)["status"] != "completed" {
		t.Fatalf("signed receipt: %v, %v", res, err)
	}
	settled := load()
	handoff := settled.Receipts[0]
	if settled.State != "completed" || handoff.ID != first.Receipts[0].ID || handoff.HandoffID != handoff.ID ||
		handoff.DeliveredAt.Format(time.RFC3339) != delivered || !handoff.AcceptedAt.IsZero() || !handoff.VerifiedAt.IsZero() {
		t.Fatalf("initial receipt did not preserve transport evidence: %+v", handoff)
	}

	origin.OperationID = "status-read"
	followupCtx := context.WithValue(t.Context(), coordinatorOriginKey{}, origin)
	followup := Submit{ID: key("run\x00worker\x00status-read"), Targets: []Target{{Resource: "shared", Action: "agent.status",
		Payload: json.RawMessage(`{"run":"` + handoff.ID + `"}`)}}}
	if _, err := a.submit(followupCtx, session, followup); err != nil {
		t.Fatal(err)
	}
	if _, err := a.receipt(followupCtx, session, followup.ID); err != nil {
		t.Fatal(err)
	}
	status, err := readSendRecord(filepath.Join(filepath.Dir(path), key(followup.ID)+".json"))
	if err != nil || status.Coordinator == nil {
		t.Fatalf("follow-up record: %v", err)
	}
	milestones := status.Coordinator.Receipts[0]
	if milestones.ID == handoff.ID || milestones.HandoffID != handoff.ID ||
		milestones.AcceptedAt.Format(time.RFC3339) != accepted || milestones.VerifiedAt.Format(time.RFC3339) != verified {
		t.Fatalf("follow-up receipt was not independently bound: %+v", milestones)
	}

	a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "receipt unavailable", http.StatusForbidden)
	})}
	if _, err := a.receipt(ctx, session, intent.ID); err == nil {
		t.Fatal("the existing receipt API should report the failed read")
	}
	restarted.recoverCoordinatorOperations(t.Context(), time.Now())
	if op := load(); op.State != "completed" || !op.ObservedAt.Equal(settled.ObservedAt) || op.Receipts[0] != handoff {
		t.Fatalf("recovery reset proved terminal facts: %+v", op)
	}
	published := map[string]coordinatorOperation{}
	client := &http.Client{Transport: relayTransport{http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/network/coordinator-operation" || req.Header.Get("Authorization") != "" {
			t.Fatalf("unexpected publication route or credential: %s", req.URL)
		}
		var op coordinatorOperation
		if err := json.NewDecoder(req.Body).Decode(&op); err != nil {
			t.Fatal(err)
		}
		published[op.OperationID] = op
		w.WriteHeader(http.StatusOK)
	})}}
	restarted.publishCoordinatorOperations(t.Context(), client)
	if len(published) != 2 || published["public-id"].State != "completed" || len(restarted.coordinatorPending) != 0 {
		t.Fatalf("replayed projection: %+v", published)
	}
}

func TestCoordinatorOperationDistinguishesRefusalFromIndeterminateRecovery(t *testing.T) {
	for _, tc := range []struct {
		name  string
		post  int
		state string
	}{{"first refusal", http.StatusForbidden, "failed"}, {"lost POST then refused read", http.StatusServiceUnavailable, "delivery_unknown"}} {
		t.Run(tc.name, func(t *testing.T) {
			executions := 0
			a := recoveryRequester(t, &executions)
			relay := a.http.Transport.(relayTransport)
			a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == "POST" && r.URL.Path == "/v1/submissions":
					http.Error(w, "submit failed", tc.post)
				case strings.HasPrefix(r.URL.Path, "/v1/submissions/"):
					http.Error(w, "receipt unavailable", http.StatusForbidden)
				default:
					relay.ServeHTTP(w, r)
				}
			})}
			origin := coordinatorOrigin{RunID: "r", WorkerID: "w", OperationID: "id"}
			ctx := context.WithValue(t.Context(), coordinatorOriginKey{}, origin)
			intent := recoveryIntent()
			intent.ID = key("r\x00w\x00id")
			session := a.creds.Session
			_, _ = a.submit(ctx, session, intent)
			path := filepath.Join(a.cfg.Dir, key(session.User), "submissions", key(intent.ID)+".json")
			record, err := readSendRecord(path)
			if err != nil || record.Coordinator == nil || record.Coordinator.State != tc.state {
				t.Fatalf("saved outcome = %+v, %v", record.Coordinator, err)
			}
		})
	}
}
