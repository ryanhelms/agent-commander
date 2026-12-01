package device

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/devicekeys"
)

func TestCoordinatorOperationManagerRetirement(t *testing.T) {
	for _, verb := range []string{"server-update", "server-trust", "server-remove"} {
		t.Run(verb, func(t *testing.T) {
			var dial func(context.Context, string, string) (net.Conn, error)
			ownerReady := make(chan struct{})
			m := retirementManager(t, func(ctx context.Context, network, address string) (net.Conn, error) {
				select {
				case <-ownerReady:
					return dial(ctx, network, address)
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			})
			s := Server{ID: "fixture", URL: testRelayURL, AutoConnect: true}
			m.servers = []Server{s}
			a := newRequester(t, nil, false, nil)
			a.cfg.Dir = filepath.Join(m.cfg.Dir, "servers", s.ID)
			a.cfg.CommanderSocket = m.cfg.CommanderSocket
			store, err := m.cfg.Secrets(s.URL)
			if err != nil {
				t.Fatal(err)
			}
			a.cfg.Secrets, a.creds.Keys = store, a.keys
			var relayCalls []string
			signoutStarted, allowSignout := make(chan struct{}), make(chan struct{}, 1)
			defer close(allowSignout)
			if verb == "server-remove" {
				a.lease = control.Lease{Session: "fixture-lease", Generation: 1}
				a.creds.Session.AccessToken = "fixture-token"
				if err := a.persistCredentials(a.creds); err != nil {
					t.Fatal(err)
				}
				a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					if req.Header.Get("Authorization") != "Bearer fixture-token" {
						http.Error(w, "missing auth", http.StatusForbidden)
						return
					}
					relayCalls = append(relayCalls, req.Method+" "+req.URL.Path)
					if req.Method == http.MethodDelete {
						close(signoutStarted)
						<-allowSignout
					}
					w.WriteHeader(http.StatusNoContent)
				})}
			}
			a.ctx, a.stop = context.WithCancel(t.Context())
			a.stop()
			m.agents[s.ID] = a

			session := a.creds.Session
			dir := filepath.Join(a.cfg.Dir, key(session.User), "submissions")
			if err := privateDir(dir); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			original := map[string]coordinatorOperation{}
			for id, state := range map[string]string{"queued": "pending", "processing": "processing", "completed": "completed"} {
				receipt := coordinatorReceipt{ID: strings.Repeat("a", 32), State: state}
				if state == "completed" {
					receipt.HandoffID = receipt.ID
					receipt.DeliveredAt = now.Add(-time.Second)
				}
				op := coordinatorOperation{
					coordinatorOrigin: coordinatorOrigin{RunID: "run", WorkerID: "worker", OperationID: id},
					SourceID:          a.coordinatorSource(session), SubmittedAt: now, ObservedAt: now, State: id,
					Receipts: []coordinatorReceipt{receipt},
				}
				record := sendRecord{Coordinator: &op}
				if err := save(filepath.Join(dir, id+".json"), record); err != nil {
					t.Fatal(err)
				}
				original[id] = op
			}
			completedPath := filepath.Join(dir, "completed.json")
			completedBytes, err := os.ReadFile(completedPath)
			if err != nil {
				t.Fatal(err)
			}
			// Model a relay read still holding its journal gate after the
			// manager stopped. The local scan can proceed once writes are fenced.
			stalePath := filepath.Join(dir, "processing.json")
			unlock, err := a.lockSubmission(t.Context(), stalePath)
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			stale := original["processing"]

			var dials atomic.Int32
			seen := make(chan coordinatorOperation, len(original))
			serveErr := make(chan error, 1)
			dial = func(_ context.Context, network, address string) (net.Conn, error) {
				if network != "unix" || address != m.cfg.CommanderSocket {
					return nil, fmt.Errorf("retirement dialed %s %s", network, address)
				}
				if dials.Add(1) != 1 {
					return nil, errors.New("fixture expected one persistent owner connection")
				}
				client, owner, err := retirementSocketPair()
				if err != nil {
					return nil, err
				}
				go func() {
					defer owner.Close()
					serveErr <- serveRetirementUpdates(owner, len(original), func(op coordinatorOperation) (int, error) {
						if err := a.saveSubmission(stalePath, &sendRecord{Coordinator: &stale}); !errors.Is(err, errSubmissionIdentityChanged) {
							return 0, fmt.Errorf("old agent journal write fence: %v", err)
						}
						seen <- op
						return http.StatusOK, nil
					})
				}()
				return client, nil
			}

			// Retirement must spool locally even when both the tray request
			// and the old agent have been canceled.
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			off := false
			editDone := make(chan error, 1)
			go func() {
				_, err := m.serverVerb(ctx, verb, serverInput{Server: s.ID, AutoConnect: &off, Pin: "sha256/new"})
				editDone <- err
			}()
			if verb == "server-remove" {
				select {
				case <-signoutStarted:
				case <-time.After(3 * time.Second):
					t.Fatal("removal did not reach sign-out")
				}
				concurrentEdit := make(chan error, 1)
				go func() {
					if _, err := m.serverVerb(t.Context(), "server-add", serverInput{URL: s.URL}); err == nil || !strings.Contains(err.Error(), "removal to finish") {
						concurrentEdit <- fmt.Errorf("re-add during credential cleanup: %v", err)
						return
					}
					_, err := m.serverVerb(t.Context(), "server-add", serverInput{URL: "other.example.test"})
					concurrentEdit <- err
				}()
				select {
				case err := <-concurrentEdit:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("sign-out blocked unrelated relay edits")
				}
				allowSignout <- struct{}{}
			}
			select {
			case err := <-editDone:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(8 * time.Second):
				t.Fatal("retirement blocked on the old agent's journal gate")
			}
			close(ownerReady)
			select {
			case err := <-serveErr:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("owner fixture did not finish serving the retirement pass")
			}
			close(seen)
			for op := range seen {
				old, ok := original[op.OperationID]
				if !ok || op.SourceID != old.SourceID || !op.SubmittedAt.Equal(old.SubmittedAt) ||
					len(op.Receipts) != 1 || op.Receipts[0].ID != old.Receipts[0].ID {
					t.Fatalf("changed operation binding: %+v", op)
				}
				delete(original, op.OperationID)
				if old.State == "completed" {
					if op.State != old.State || !op.ObservedAt.Equal(old.ObservedAt) || op.Receipts[0] != old.Receipts[0] {
						t.Fatalf("completion changed: %+v", op)
					}
				} else if op.State != "delivery_unknown" || op.Receipts[0].State != op.State || !op.ObservedAt.After(old.ObservedAt) {
					t.Fatalf("live receipt did not retire: %+v", op)
				}
			}
			if len(original) != 0 {
				t.Fatalf("missing updates: %+v", original)
			}
			if verb == "server-trust" {
				m.mu.Lock()
				activation := m.activations[s.ID]
				m.mu.Unlock()
				if activation == nil {
					t.Fatal("trust reset did not schedule a replacement")
				}
				select {
				case <-activation.done:
				case <-time.After(2 * time.Second):
					t.Fatal("replacement activation did not finish")
				}
				if replacement, err := m.agentUse(s.ID, false); err != nil || replacement == a {
					t.Fatalf("trust reset did not expose a new agent: %v", err)
				}
			}
			got, err := os.ReadFile(completedPath)
			if verb == "server-remove" {
				if got := strings.Join(relayCalls, ", "); got != "DELETE /v1/session, POST /v1/auth/signout" {
					t.Fatalf("removal did not preserve authenticated sign-out: %s", got)
				}
				if _, err := store.Load(); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("removed credentials remain: %v", err)
				}
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("removed journal remains: %v", err)
				}
			} else {
				if err != nil || !bytes.Equal(got, completedBytes) {
					t.Fatalf("completed journal changed: %v", err)
				}
				record, err := readSendRecord(stalePath)
				if err != nil || record.Coordinator.State != "delivery_unknown" {
					t.Fatalf("retired journal was not saved: %+v, %v", record, err)
				}
			}
		})
	}
}

func TestCoordinatorOperationManagerOutboxRestart(t *testing.T) {
	for _, verb := range []string{"server-update", "server-remove"} {
		t.Run(verb, func(t *testing.T) {
			var available atomic.Bool
			offline := make(chan struct{}, 1)
			seen := make(chan coordinatorOperation)
			ack := make(chan struct{})
			m := retirementManager(t, func(_ context.Context, _, _ string) (net.Conn, error) {
				if !available.Load() {
					select {
					case offline <- struct{}{}:
					default:
					}
					return nil, errors.New("owner offline")
				}
				client, owner := net.Pipe()
				go func() {
					defer owner.Close()
					_ = serveRetirementUpdates(owner, 2, func(op coordinatorOperation) (int, error) {
						select {
						case seen <- op:
						case <-t.Context().Done():
							return 0, t.Context().Err()
						}
						select {
						case <-ack:
							return http.StatusOK, nil
						case <-t.Context().Done():
							return 0, t.Context().Err()
						}
					})
				}()
				return client, nil
			})

			server, _ := savedRetirementJournal(t, m)
			a := newRequester(t, []control.Resource{{ID: "shared", Actions: []string{"agent.handoff"}}}, false,
				func(child control.Child, _ json.RawMessage) any {
					return map[string]any{"run": child.ID, "state": "delivered", "deliveredAt": "2026-11-28T18:00:00Z"}
				})
			a.cfg.Dir = filepath.Join(m.cfg.Dir, "servers", server.ID)
			a.cfg.CommanderSocket = m.cfg.CommanderSocket
			session := a.creds.Session
			journal := filepath.Join(a.cfg.Dir, key(session.User), "submissions")
			submit := func(id string, settle bool) coordinatorOperation {
				t.Helper()
				origin := coordinatorOrigin{RunID: "run", WorkerID: "worker", OperationID: id}
				ctx := context.WithValue(t.Context(), coordinatorOriginKey{}, origin)
				intent := recoveryIntent()
				intent.ID = origin.submissionID()
				if _, err := a.submit(ctx, session, intent); err != nil {
					t.Fatal(err)
				}
				if settle {
					if _, err := a.receipt(ctx, session, intent.ID); err != nil {
						t.Fatal(err)
					}
				}
				record, err := readSendRecord(filepath.Join(journal, key(intent.ID)+".json"))
				if err != nil || record.Coordinator == nil {
					t.Fatalf("read submission %s: %v", id, err)
				}
				return *record.Coordinator
			}
			completed := submit("completed", true)
			pending := submit("pending", false)
			if completed.State != "completed" || completed.Receipts[0].DeliveredAt.IsZero() ||
				completed.Receipts[0].HandoffID != completed.Receipts[0].ID || pending.State != "processing" {
				t.Fatalf("fixture did not journal signed completion and unresolved activity: %+v, %+v", completed, pending)
			}
			off := false
			if _, err := m.serverVerb(t.Context(), verb, serverInput{Server: server.ID, AutoConnect: &off}); err != nil {
				t.Fatal(err)
			}
			awaitRetirementDial(t, offline)
			m.Close()
			select {
			case <-offline:
			default:
			}
			if verb == "server-remove" {
				if _, err := os.Stat(journal); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("removed relay journal: %v", err)
				}
			}

			restarted, err := NewManager(t.Context(), m.cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(restarted.Close)
			awaitRetirementDial(t, offline)
			if servers := restarted.Summaries(); verb == "server-remove" && len(servers) != 0 ||
				verb == "server-update" && (len(servers) != 1 || servers[0].AutoConnect || servers[0].State != "offline") {
				t.Fatalf("relay was active after restart: %+v", servers)
			}
			dir := restarted.coordinatorOutboxDir()
			if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
				t.Fatalf("restart outbox: %v, %v", files, err)
			}
			available.Store(true)
			restarted.coordinatorOutboxWake <- struct{}{}
			received := make(map[string]bool)
			for range 2 {
				select {
				case op := <-seen:
					if !restarted.mu.TryLock() {
						t.Fatal("publisher held the manager state lock while awaiting acknowledgment")
					}
					restarted.mu.Unlock()
					if !restarted.edit.TryLock() {
						t.Fatal("publisher held the manager edit lock while awaiting acknowledgment")
					}
					restarted.edit.Unlock()
					if received[op.OperationID] {
						t.Fatalf("duplicate update: %+v", op)
					}
					received[op.OperationID] = true
					original := completed
					switch op.OperationID {
					case completed.OperationID:
						if op.State != completed.State || !op.ObservedAt.Equal(completed.ObservedAt) ||
							len(op.Receipts) != 1 || op.Receipts[0] != completed.Receipts[0] {
							t.Fatalf("completion evidence changed: %+v", op)
						}
					case pending.OperationID:
						original = pending
						if op.State != "delivery_unknown" || !op.ObservedAt.After(pending.ObservedAt) ||
							len(op.Receipts) != 1 || op.Receipts[0] != (coordinatorReceipt{ID: pending.Receipts[0].ID, State: "delivery_unknown"}) {
							t.Fatalf("unresolved receipt did not retire: %+v", op)
						}
					default:
						t.Fatalf("unexpected operation: %+v", op)
					}
					if op.RunID != original.RunID || op.WorkerID != original.WorkerID || op.SourceID != original.SourceID ||
						!op.SubmittedAt.Equal(original.SubmittedAt) {
						t.Fatalf("operation binding changed: %+v", op)
					}
					raw, err := json.Marshal(op)
					if err != nil {
						t.Fatal(err)
					}
					got, err := os.ReadFile(filepath.Join(dir, key(string(raw))+".json"))
					if err != nil || !bytes.Equal(raw, got) {
						t.Fatalf("snapshot missing before owner acknowledgment: %v", err)
					}
					ack <- struct{}{}
				case <-time.After(3 * time.Second):
					t.Fatal("owner did not receive retirement snapshot")
				}
			}
			waitForRetirementOutbox(t, dir, 0, ".json")
		})
	}
}

func TestCoordinatorOperationManagerRetirementPreservesSourceOnFailure(t *testing.T) {
	for _, failure := range []string{"read", "spool"} {
		t.Run(failure, func(t *testing.T) {
			m := retirementManager(t, func(context.Context, string, string) (net.Conn, error) {
				return nil, errors.New("owner offline")
			})
			server, dir := savedRetirementJournal(t, m)
			path := filepath.Join(dir, "original.json")
			now := time.Now().UTC()
			op := coordinatorOperation{
				coordinatorOrigin: coordinatorOrigin{RunID: "run", WorkerID: "worker", OperationID: "pending"},
				SourceID:          key("enrollment"), SubmittedAt: now, ObservedAt: now, State: "queued",
				Receipts: []coordinatorReceipt{{ID: strings.Repeat("c", 32), State: "pending"}},
			}
			blocked := path
			if failure == "spool" {
				blocked = m.coordinatorOutboxDir()
			}
			if err := os.WriteFile(blocked, []byte("blocked"), 0600); err != nil {
				t.Fatal(err)
			}
			record := sendRecord{Coordinator: &op}
			if failure == "spool" {
				if err := save(path, record); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			in := serverInput{Server: server.ID}
			if _, err := m.serverVerb(t.Context(), "server-remove", in); err == nil {
				t.Fatal("removal succeeded despite local retirement failure")
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, before) {
				t.Fatalf("source changed after failure: %v", err)
			}
			if servers := m.Summaries(); len(servers) != 1 || servers[0].ID != server.ID {
				t.Fatalf("relay removed despite local failure: %+v", servers)
			}
			if err := os.Remove(blocked); err != nil {
				t.Fatal(err)
			}
			if err := save(path, record); err != nil {
				t.Fatal(err)
			}
			if _, err := m.serverVerb(t.Context(), "server-remove", in); err != nil {
				t.Fatal(err)
			}
			waitForRetirementOutbox(t, m.coordinatorOutboxDir(), 1, ".json")
		})
	}
}

func TestCoordinatorOperationManagerRetirementRestoresActivation(t *testing.T) {
	for _, tc := range []struct{ verb, failure string }{
		{"server-update", "stage"}, {"server-update", "persist"},
		{"server-trust", "stage"}, {"server-trust", "persist"},
		{"server-remove", "stage"}, {"server-remove", "persist"},
		{"server-trust", "persist-after-pin-loss"},
	} {
		t.Run(tc.verb+"/"+tc.failure, func(t *testing.T) {
			m := retirementManager(t, func(context.Context, string, string) (net.Conn, error) {
				return nil, errors.New("owner offline")
			})
			s, dir := savedRetirementJournal(t, m)
			s.URL, s.Pin = "https://127.0.0.1:0", "sha256/old"
			m.servers[0] = s
			if err := m.persist(); err != nil {
				t.Fatal(err)
			}
			savedConfig, err := os.ReadFile(m.listPath())
			if err != nil {
				t.Fatal(err)
			}
			store, err := m.cfg.Secrets(s.URL)
			if err != nil {
				t.Fatal(err)
			}
			fixture := newRequester(t, nil, false, nil)
			fixture.cfg.Secrets, fixture.creds.Keys = store, fixture.keys
			fixture.creds.Session.AccessToken = "fixture-token"
			if err := fixture.persistCredentials(fixture.creds); err != nil {
				t.Fatal(err)
			}
			before, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			m.mu.Lock()
			m.start(s)
			original := m.activations[s.ID]
			m.mu.Unlock()
			old := waitManagerAgent(t, m, s.ID)

			path := filepath.Join(dir, "original.json")
			now := time.Now().UTC()
			op := coordinatorOperation{
				coordinatorOrigin: coordinatorOrigin{RunID: "run", WorkerID: "worker", OperationID: "finished"},
				SourceID:          key("enrollment"), SubmittedAt: now, ObservedAt: now, State: "delivery_unknown",
				Receipts: []coordinatorReceipt{{ID: strings.Repeat("c", 32), State: "delivery_unknown"}},
			}
			if err := save(path, sendRecord{Coordinator: &op}); err != nil {
				t.Fatal(err)
			}
			savedJournal, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			blocked := m.coordinatorOutboxDir()
			configPath := m.listPath()
			if tc.failure == "stage" {
				if err := os.WriteFile(blocked, []byte("blocked"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				blocked = m.listPath()
				configPath += ".backup"
				if err := os.Rename(blocked, configPath); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(blocked, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.failure == "persist-after-pin-loss" {
				// Model a TLS mismatch observed before its callback gets the edit lock.
				original.pinMismatch.Store(true)
			}
			off := false
			_, err = m.serverVerb(t.Context(), tc.verb, serverInput{Server: s.ID, AutoConnect: &off, Pin: "sha256/new"})
			if err == nil || (tc.failure == "stage") != strings.Contains(err.Error(), "retire coordinator journal") {
				t.Fatalf("unexpected edit result: %v", err)
			}
			if got := m.Summaries(); len(got) != 1 || got[0].Server != s {
				t.Fatalf("failed edit changed the saved relay: %+v", got)
			}
			if got, err := os.ReadFile(configPath); err != nil || !bytes.Equal(got, savedConfig) {
				t.Fatalf("failed edit changed config on disk: %v", err)
			}
			if tc.failure == "persist-after-pin-loss" {
				m.mu.Lock()
				replacement := m.activations[s.ID]
				m.mu.Unlock()
				if _, err := m.agentUse(s.ID, false); replacement != nil || !errors.Is(err, ErrPinMismatch) {
					t.Fatalf("pin loss should block reactivation: %v, %v", replacement != nil, err)
				}
			} else if replacement := waitManagerAgent(t, m, s.ID); replacement == old || replacement.cfg.Pin != s.Pin {
				t.Fatal("failed edit did not restore activation with the saved pin")
			}
			if got, err := store.Load(); err != nil || !bytes.Equal(got, before) {
				t.Fatalf("failed edit changed credentials: %v", err)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, savedJournal) {
				t.Fatalf("failed edit changed the terminal journal: %v", err)
			}
			if tc.failure != "stage" {
				waitForRetirementOutbox(t, m.coordinatorOutboxDir(), 1, ".json")
			}
		})
	}
}

func TestCoordinatorOperationManagerOutboxKeepsPermanentRejections(t *testing.T) {
	ownerReady := make(chan struct{})
	statuses := map[string]int{"bad": http.StatusBadRequest, "denied": http.StatusForbidden,
		"conflict": http.StatusConflict, "good": http.StatusOK}
	served := make(chan error, 1)
	m := retirementManager(t, func(ctx context.Context, _, _ string) (net.Conn, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ownerReady:
		}
		client, owner := net.Pipe()
		go func() {
			defer owner.Close()
			err := serveRetirementUpdates(owner, len(statuses), func(op coordinatorOperation) (int, error) {
				if status := statuses[op.OperationID]; status != 0 {
					return status, nil
				}
				return 0, fmt.Errorf("unexpected operation: %s", op.OperationID)
			})
			select {
			case served <- err:
			case <-t.Context().Done():
			}
		}()
		return client, nil
	})
	server, journal := savedRetirementJournal(t, m)
	want := make(map[string][]byte)
	for id, status := range statuses {
		now := time.Now().UTC()
		op := coordinatorOperation{
			coordinatorOrigin: coordinatorOrigin{RunID: "run", WorkerID: "worker", OperationID: id},
			SourceID:          key("enrollment"), SubmittedAt: now, ObservedAt: now, State: "completed",
			Receipts: []coordinatorReceipt{{ID: strings.Repeat("d", 32), State: "completed"}},
		}
		if err := save(filepath.Join(journal, id+".json"), sendRecord{Coordinator: &op}); err != nil {
			t.Fatal(err)
		}
		if status != http.StatusOK {
			raw, err := json.Marshal(op)
			if err != nil {
				t.Fatal(err)
			}
			want[key(string(raw))+".rejected"] = raw
		}
	}
	dir := m.coordinatorOutboxDir()
	if err := privateDir(dir); err != nil {
		t.Fatal(err)
	}
	malformed := []byte("invalid JSON")
	if err := os.WriteFile(filepath.Join(dir, "!.json"), malformed, 0600); err != nil {
		t.Fatal(err)
	}
	want["!.rejected"] = malformed
	if _, err := m.serverVerb(t.Context(), "server-remove", serverInput{Server: server.ID}); err != nil {
		t.Fatal(err)
	}
	close(ownerReady)
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("permanent rejection blocked the owner publisher")
	}
	waitForRetirementOutbox(t, dir, len(want), ".rejected")
	for name, raw := range want {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("rejected snapshot %s was not preserved: %v", name, err)
		}
	}
}

func savedRetirementJournal(t *testing.T, m *Manager) (Server, string) {
	t.Helper()
	server := Server{ID: "fixture", URL: testRelayURL, AutoConnect: true}
	m.servers = []Server{server}
	if err := m.persist(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(m.cfg.Dir, "servers", server.ID, key("owner"), "submissions")
	if err := privateDir(dir); err != nil {
		t.Fatal(err)
	}
	return server, dir
}

func awaitRetirementDial(t *testing.T, offline <-chan struct{}) {
	t.Helper()
	select {
	case <-offline:
	case <-time.After(3 * time.Second):
		t.Fatal("publisher did not try the unavailable owner")
	}
}

func waitForRetirementOutbox(t *testing.T, dir string, count int, extension string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		files, err := os.ReadDir(dir)
		matching := 0
		for _, file := range files {
			if filepath.Ext(file.Name()) == extension {
				matching++
			}
		}
		if err == nil && len(files) == count && matching == count {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("outbox files = %v, %v, want %d", files, err, count)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func retirementManager(t *testing.T, dial func(context.Context, string, string) (net.Conn, error)) *Manager {
	t.Helper()
	dir := t.TempDir()
	m, err := NewManager(t.Context(), ManagerConfig{
		Dir: filepath.Join(dir, "state"), CommanderSocket: filepath.Join(dir, "commander.sock"),
		Secrets: func(relay string) (devicekeys.Store, error) {
			return devicekeys.Directory(filepath.Join(dir, "secrets", key(relay)))
		},
		OpenBrowser: func(string) error { return nil }, NoPresence: true, retirementDial: dial,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func retirementSocketPair() (net.Conn, net.Conn, error) {
	// Real Unix HTTP transport without a pathname bind, which the shell
	// sandbox denies. The production dial uses the configured owner path.
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		return nil, nil, err
	}
	clientFile, ownerFile := os.NewFile(uintptr(fds[0]), "retirement-client"), os.NewFile(uintptr(fds[1]), "retirement-owner")
	defer clientFile.Close()
	defer ownerFile.Close()
	client, err := net.FileConn(clientFile)
	if err != nil {
		return nil, nil, err
	}
	owner, err := net.FileConn(ownerFile)
	if err != nil {
		client.Close()
		return nil, nil, err
	}
	return client, owner, nil
}

func serveRetirementUpdates(conn net.Conn, count int, accept func(coordinatorOperation) (int, error)) error {
	reader := bufio.NewReader(conn)
	for range count {
		req, err := http.ReadRequest(reader)
		if err != nil {
			return err
		}
		if req.Method != http.MethodPost || req.URL.Path != "/v1/network/coordinator-operation" || req.Header.Get("Authorization") != "" {
			req.Body.Close()
			return fmt.Errorf("unexpected owner request: %s %s", req.Method, req.URL)
		}
		var op coordinatorOperation
		err = json.NewDecoder(req.Body).Decode(&op)
		req.Body.Close()
		if err != nil {
			return err
		}
		status, err := accept(op)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(conn, "HTTP/1.1 %d %s\r\nContent-Length: 0\r\n\r\n", status, http.StatusText(status)); err != nil {
			return err
		}
	}
	return nil
}
