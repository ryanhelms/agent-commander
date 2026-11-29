package device

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/identity"
)

func TestCoordinatorOperationPublishesExactReceiptAndRetriesAfterRestart(t *testing.T) {
	ctx := t.Context()
	const run, worker, operation = "run-local", "worker-local", "public-operation"
	var relayCalls int
	a := newRequester(t, []control.Resource{{ID: "remote-private", Actions: []string{"agent.ask"}}}, false,
		func(control.Child, json.RawMessage) any {
			relayCalls++
			return map[string]string{"answer": "private-result"}
		})
	p := &pilotPeer{handle: "test", actor: worker, run: run, bearer: "private-bearer", api: a.Handler()}

	var fail atomic.Bool
	published := make(chan coordinatorOperation, 10)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/network/coordinator", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+p.bearer {
			http.Error(w, "invalid actor", http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"run": run, "worker": worker})
	})
	mux.HandleFunc("POST /v1/network/coordinator-operation", func(w http.ResponseWriter, r *http.Request) {
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		var op coordinatorOperation
		if err := d.Decode(&op); err != nil || r.Header.Get("Authorization") != "" ||
			op.RunID != run || op.WorkerID != worker || op.OperationID != operation || op.SourceID != a.coordinatorSource(a.creds.Session) {
			t.Errorf("invalid or unscoped projection: %+v, %v", op, err)
			http.Error(w, "invalid", http.StatusBadRequest)
			return
		}
		published <- op
		if fail.Load() {
			http.Error(w, "owner unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	a.cfg.CommanderSocket = coordinatorOwnerSocket(t, mux)
	intent := Submit{ID: operation, Targets: []Target{{
		Resource: "remote-private", Action: "agent.ask", Payload: json.RawMessage(`{"question":"private-request"}`),
	}}}
	// A missing proof must not start a relay action or leave a journal claim.
	wrong := &pilotPeer{handle: p.handle, actor: p.actor, run: p.run, bearer: "invalid", api: p.api}
	if _, why := wrong.call(t, ctx, "/coordinator/submit", intent); why == "" || relayCalls != 0 {
		t.Fatal("unproven coordinator was allowed to submit")
	}
	assertNext := func(expected string) coordinatorOperation {
		t.Helper()
		select {
		case got := <-published:
			if got.State != expected || got.ObservedAt.IsZero() {
				t.Fatalf("published %s at %v, want %s", got.State, got.ObservedAt, expected)
			}
			return got
		default:
			t.Fatalf("no owner update for %s", expected)
			return coordinatorOperation{}
		}
	}
	p.must(t, ctx, "/coordinator/submit", intent, nil)
	a.publishCoordinatorOperations(ctx)
	running := assertNext("processing")

	a.expireCoordinatorOperations(ctx, identity.Session{})
	a.publishCoordinatorOperations(ctx)
	uncertain := assertNext("delivery_unknown")
	if !uncertain.ObservedAt.After(running.ObservedAt) {
		t.Fatal("identity loss reused the original observation timestamp")
	}

	p.must(t, ctx, "/coordinator/receipt", map[string]string{"id": operation}, nil)
	fail.Store(true)
	a.publishCoordinatorOperations(ctx)
	terminal := assertNext("completed")
	if !terminal.ObservedAt.After(uncertain.ObservedAt) {
		t.Fatal("verified terminal evidence did not supersede uncertainty")
	}
	id := key(run + "\x00" + worker + "\x00" + operation)
	path := filepath.Join(a.cfg.Dir, key(a.creds.Session.User), "submissions", key(id)+".json")
	rec, err := readSendRecord(path)
	if err != nil || rec.pendingAudit() || !rec.Coordinator.pending() {
		t.Fatalf("terminal publication did not survive after audit settlement: %+v, %v", rec.Coordinator, err)
	}

	// A new device process can deliver the durable update without relay auth.
	restarted := &Agent{cfg: a.cfg}
	fail.Store(false)
	restarted.publishCoordinatorOperations(context.Background())
	retried := assertNext("completed")
	if retried != terminal {
		t.Fatalf("transport retry changed the exact observation: %+v, want %+v", retried, terminal)
	}
	restarted.publishCoordinatorOperations(ctx)
	if len(published) != 0 {
		t.Fatal("acknowledged outcome was sent again")
	}
}

func coordinatorOwnerSocket(t *testing.T, handler http.Handler) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ac-op-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "owner.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: time.Second}
	go server.Serve(listener)
	t.Cleanup(func() { _ = server.Close() })
	return path
}

func TestCoordinatorOperationAcknowledgesOnlyItsPublishedSnapshot(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	started := make(chan coordinatorOperation, 2)
	acknowledge := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/network/coordinator-operation", func(w http.ResponseWriter, req *http.Request) {
		var op coordinatorOperation
		if err := json.NewDecoder(req.Body).Decode(&op); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		started <- op
		select {
		case <-acknowledge:
			w.WriteHeader(http.StatusOK)
		case <-req.Context().Done():
		}
	})
	a := &Agent{cfg: Config{Dir: dir, CommanderSocket: coordinatorOwnerSocket(t, mux)}}
	path := filepath.Join(dir, key("account"), "submissions", "receipt.json")
	if err := privateDir(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	var record sendRecord
	write := func(state string) {
		t.Helper()
		unlock, err := a.lockSubmission(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		if record.Coordinator == nil {
			record.Coordinator = &coordinatorProjection{coordinatorOperation: coordinatorOperation{OperationID: "public"}}
		}
		record.Coordinator = record.Coordinator.withState(state)
		if err := a.saveSubmission(path, &record); err != nil {
			t.Fatal(err)
		}
	}
	next := func() coordinatorOperation {
		t.Helper()
		select {
		case op := <-started:
			return op
		case <-ctx.Done():
			t.Fatal("owner did not receive the projection")
			return coordinatorOperation{}
		}
	}
	write("processing")
	finished := make(chan struct{})
	go func() {
		a.publishCoordinatorOperations(ctx)
		close(finished)
	}()
	if op := next(); op.State != "processing" {
		t.Fatalf("first projection = %+v, want processing", op)
	}
	write("completed")
	close(acknowledge)
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("the earlier publication did not return")
	}
	current, err := readSendRecord(path)
	if err != nil || current.Coordinator == nil || !current.Coordinator.pending() || current.Coordinator.State != "completed" {
		t.Fatalf("old acknowledgement changed the newer receipt: %+v, %v", current.Coordinator, err)
	}
	a.publishCoordinatorOperations(ctx)
	if op := next(); op.State != "completed" {
		t.Fatalf("second projection = %+v, want completed", op)
	}
}

func TestCoordinatorOperationRequiresProvableFanoutEvidence(t *testing.T) {
	for _, tc := range []struct {
		statuses string
		state    string
	}{
		{"pending", "queued"},
		{"pending processing", "processing"},
		{"completed declined:unsigned", "delivery_unknown"},
		{"completed:unsigned", "delivery_unknown"},
		{"processing uncertain", "delivery_unknown"},
		{"completed", "completed"},
		{"revoked", "cancelled"},
		{"completed denied", "failed"},
		{"completed revoked", "failed"},
	} {
		var aggregate coordinatorAggregate
		for _, status := range strings.Fields(tc.statuses) {
			state, _, unsigned := strings.Cut(status, ":")
			aggregate.add(state, !unsigned)
		}
		if got := aggregate.state(); got != tc.state {
			t.Errorf("%s: got %s, want %s", tc.statuses, got, tc.state)
		}
	}
}

func TestCoordinatorOperationVerifiedActivePollRenewsObservation(t *testing.T) {
	ctx := t.Context()
	a := newRequester(t, []control.Resource{{ID: "remote", Actions: []string{"agent.ask"}}}, true,
		func(control.Child, json.RawMessage) any { return struct{}{} })
	session := a.creds.Session
	const id = "operation"
	owner := &coordinatorOperation{RunID: "run", WorkerID: "worker", OperationID: id, SourceID: a.coordinatorSource(session)}
	intent := Submit{ID: id, Targets: []Target{
		{Resource: "remote", Action: "agent.ask", Payload: json.RawMessage(`{"question":"Confirm the result"}`)},
	}}
	if _, err := a.submitOwned(ctx, session, intent, owner); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.cfg.Dir, key(session.User), "submissions", key(id)+".json")
	load := func() *coordinatorProjection {
		t.Helper()
		r, err := readSendRecord(path)
		if err != nil || r.Coordinator == nil {
			t.Fatalf("missing journal projection: %+v, %v", r.Coordinator, err)
		}
		return r.Coordinator
	}
	original, err := readSendRecord(path)
	if err != nil || original.Coordinator == nil || original.Coordinator.State != "processing" {
		t.Fatalf("missing first verified processing receipt: %+v, %v", original.Coordinator, err)
	}

	stale := time.Now().UTC().Add(-time.Minute)
	original.Coordinator.ObservedAt, original.Coordinator.PublishedAt = stale, &stale
	if err := save(path, &original); err != nil {
		t.Fatal(err)
	}
	a.pollReceipts(ctx)
	fresh := load()
	if fresh.State != "processing" || !fresh.ObservedAt.After(stale) || !fresh.pending() {
		t.Fatalf("verified repeat receipt did not renew liveness: %+v", fresh)
	}
	if got := fresh.withVerifiedState("processing"); got != fresh {
		t.Fatal("immediate duplicate receipt renewed liveness unnecessarily")
	}

	a.pollReceipts(ctx)
	completed := load()
	if completed.State != "completed" || !completed.ObservedAt.After(fresh.ObservedAt) {
		t.Fatalf("verified completion did not settle the active receipt: %+v", completed)
	}
	if completed.withVerifiedState("completed") != completed || completed.withVerifiedState("processing") != completed {
		t.Fatal("a repeat or earlier state changed a terminal receipt")
	}
}
