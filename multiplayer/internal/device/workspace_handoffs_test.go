package device

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/testpilot"
	"github.com/jackc/pgx/v5"
)

func TestWorkspaceHandoffDecisionsAffectOnlySelectedItem(t *testing.T) {
	pilot := testpilot.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	sender := startPeer(t, ctx, pilot, 0, "alice", nil)
	owner := startPeer(t, ctx, pilot, 1, "bob", nil)
	for _, peer := range []*pilotPeer{sender, owner} {
		peer.must(t, ctx, "/tray/login", input{Handle: peer.handle}, nil)
		peer.waitOnline(t, ctx)
	}
	sender.must(t, ctx, "/tray/request", input{Handle: owner.handle}, nil)
	owner.must(t, ctx, "/tray/accept", input{Handle: sender.handle}, nil)
	var group, workspace struct{ ID string }
	owner.must(t, ctx, "/tray/group-create", input{Name: "Handoff partners"}, &group)
	owner.must(t, ctx, "/tray/group-add", input{Group: group.ID, Handle: sender.handle}, nil)
	owner.must(t, ctx, "/tray/workspace-create", input{
		Name: "Pilot", Goal: "Review queued handoffs", Repository: "commander/test",
		Base: "develop", Group: group.ID, Integration: "pull_request",
	}, &workspace)
	const inbox = "owner-decision-inbox"
	owner.must(t, ctx, "/tray/resource-add", input{ID: inbox, Workspace: workspace.ID, Kind: "agent", Name: "Bob's workspace", Target: owner.run}, nil)
	for _, action := range []string{"agent.handoff", "agent.result"} {
		owner.must(t, ctx, "/tray/grant", input{Resource: inbox, Handle: sender.handle, Capability: action, Approval: "auto", MaxUses: 100}, nil)
	}
	payload := json.RawMessage(`{"title":"Check the revision","task":"Confirm expected HEAD","expectedHead":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
	var requests [3]Submit
	var ids [3]string
	var delivered [3]any
	for i := range ids {
		requests[i] = Submit{ID: fmt.Sprintf("review-item-%d", i), Targets: []Target{{inbox, "agent.handoff", payload}}}
		sender.must(t, ctx, "/coordinator/submit", requests[i], nil)
		receipt := sender.completed(t, ctx, requests[i].ID, 1)[inbox]
		ids[i], delivered[i] = receipt.ID, receipt.Result["deliveredAt"]
		if ids[i] == "" || delivered[i] == nil {
			t.Fatalf("missing durable delivery for row %d: %+v", i, receipt)
		}
	}
	queueIDs := func() []string {
		t.Helper()
		var queue struct{ Approvals []Approval }
		owner.must(t, ctx, "/tray/approvals", input{}, &queue)
		got := make([]string, 0, len(queue.Approvals))
		for _, row := range queue.Approvals {
			if !row.WorkspaceHandoff || row.Resource != inbox {
				t.Fatalf("unexpected queue row: %+v", row)
			}
			got = append(got, row.ID)
		}
		return got
	}
	assertQueue := func(want ...string) {
		t.Helper()
		got := queueIDs()
		if !slices.Equal(got, want) {
			t.Fatalf("queue IDs = %v, want %v", got, want)
		}
	}
	readQueued := func(i int) []byte {
		t.Helper()
		session, err := owner.agent.getSession(ctx)
		if err != nil {
			t.Fatal(err)
		}
		state := owner.agent.localConfig(session).StateDir
		body, err := os.ReadFile(filepath.Join(state, "workspace-handoffs", "pending", ids[i]+".json"))
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	for !slices.Equal(queueIDs(), ids[:]) {
		if !wait(ctx, 50*time.Millisecond) {
			t.Fatal("all three handoffs did not reach the owner queue")
		}
	}
	older, newer := readQueued(0), readQueued(2)
	owner.must(t, ctx, "/tray/approve", input{ID: ids[1]}, nil)

	// Restart the owner helper after recording Start and before checking
	// execution. The selected ID remains the single durable instruction.
	cfg := owner.agent.cfg
	owner.agent.Close()
	var err error
	owner.agent, err = New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.agent.Close)
	owner.api = owner.agent.Handler()
	owner.waitOnline(t, ctx)
	for {
		if _, started := owner.workspaceRuns.Load(ids[1]); started {
			break
		}
		if !wait(ctx, 50*time.Millisecond) {
			t.Fatal("Start did not resume after restarting the owner helper")
		}
	}
	assertQueue(ids[0], ids[2])
	if !bytes.Equal(older, readQueued(0)) || !bytes.Equal(newer, readQueued(2)) {
		t.Fatal("Start rewrote another queued handoff")
	}
	owner.must(t, ctx, "/tray/deny", input{ID: ids[0]}, nil)
	assertQueue(ids[2])
	if !bytes.Equal(newer, readQueued(2)) {
		t.Fatal("Decline rewrote the remaining queued handoff")
	}

	for _, retry := range []struct{ route, id string }{{"/tray/approve", ids[1]}, {"/tray/deny", ids[0]}} {
		if _, why := owner.call(t, ctx, retry.route, input{ID: retry.id}); why == "" {
			t.Fatalf("repeated owner decision succeeded for %s", retry.id)
		}
	}
	for i, want := range []string{"declined", "verified", "delivered"} {
		sender.must(t, ctx, "/coordinator/submit", requests[i], nil)
		replayed := sender.completed(t, ctx, requests[i].ID, 1)[inbox]
		if replayed.ID != ids[i] || replayed.Result["deliveredAt"] != delivered[i] {
			t.Fatalf("replayed send changed receipt for row %d: %+v", i, replayed)
		}
		query, _ := json.Marshal(map[string]string{"run": ids[i]})
		var receipt struct {
			Result struct{ Run, State, Failure, DeliveredAt, AcceptedAt, VerifiedAt string }
			Status string
		}
		sender.must(t, ctx, "/tray/send", input{Resource: inbox, Capability: "agent.result", Payload: query}, &receipt)
		if receipt.Status != "completed" || receipt.Result.Run != ids[i] || receipt.Result.State != want ||
			receipt.Result.DeliveredAt != delivered[i] ||
			(want == "declined" && receipt.Result.Failure != "workspace_handoff_declined") ||
			(want == "verified") != (receipt.Result.AcceptedAt != "" && receipt.Result.VerifiedAt != "") {
			t.Fatalf("unexpected signed result for row %d: %+v", i, receipt)
		}
	}
	if n := owner.workspaceStarts.Load(); n != 1 {
		t.Fatalf("workspace started %d handoffs, want one", n)
	}
	session, err := owner.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resources := owner.agent.localConfig(session).Resources
	if index := slices.IndexFunc(resources, func(r actions.Resource) bool { return r.ID == inbox }); index < 0 || resources[index].AutoStart {
		t.Fatal("individual Start changed the workspace Auto-start setting")
	}
}

func TestWorkspaceHandoffAcrossRelayEdges(t *testing.T) {
	pilot := testpilot.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	sender := startPeer(t, ctx, pilot, 0, "alice", nil)
	owner := startPeer(t, ctx, pilot, 1, "bob", nil)
	for _, peer := range []*pilotPeer{sender, owner} {
		peer.must(t, ctx, "/tray/login", input{Handle: peer.handle}, nil)
		peer.waitOnline(t, ctx)
	}
	sender.must(t, ctx, "/tray/request", input{Handle: owner.handle}, nil)
	owner.must(t, ctx, "/tray/accept", input{Handle: sender.handle}, nil)
	var group, workspace struct{ ID string }
	owner.must(t, ctx, "/tray/group-create", input{Name: "Handoff partner"}, &group)
	owner.must(t, ctx, "/tray/workspace-create", input{
		Name: "Pilot", Goal: "Check delivery", Repository: "commander/test",
		Base: "develop", Group: group.ID, Integration: "pull_request",
	}, &workspace)
	const inbox = "durable-bob"
	owner.must(t, ctx, "/tray/resource-add", input{ID: inbox, Workspace: workspace.ID, Kind: "agent", Name: "Bob's workspace", Target: owner.run}, nil)
	for _, action := range []string{"agent.handoff", "agent.status", "agent.result"} {
		owner.must(t, ctx, "/tray/grant", input{Resource: inbox, Handle: sender.handle, Capability: action, Approval: "auto", MaxUses: 100}, nil)
	}
	var offered struct{ Resources []control.Resource }
	sender.must(t, ctx, "/coordinator/discover", struct{}{}, &offered)
	if slices.ContainsFunc(offered.Resources, func(r control.Resource) bool { return r.ID == inbox }) {
		t.Fatal("paired friend outside the workspace discovered its handoff grant")
	}
	owner.must(t, ctx, "/tray/group-add", input{Group: group.ID, Handle: sender.handle}, nil)
	const expected = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	payload := json.RawMessage(`{"title":"Pilot restart check","task":"Check this revision","expectedHead":"` + expected + `"}`)

	// The real requester waits for an authenticated, durable recipient receipt.
	// Separate real clients use private TLS, PostgreSQL, and JetStream, with
	// local Commander provider calls stubbed at the owner's Unix socket.
	const samples = 40
	latencies := make([]time.Duration, 0, samples)
	handoffs := make([]string, 0, samples)
	var failures int
	for i := 0; i < samples; i++ {
		started := time.Now()
		raw, why := sender.call(t, ctx, "/tray/send", input{Resource: inbox, Capability: "agent.handoff", Payload: payload})
		var receipt struct {
			Result struct{ Run, DeliveredAt, AcceptedAt, VerifiedAt string }
			Status string
		}
		if why != "" || json.Unmarshal(raw, &receipt) != nil || receipt.Status != "completed" ||
			receipt.Result.Run == "" || receipt.Result.DeliveredAt == "" || receipt.Result.AcceptedAt != "" || receipt.Result.VerifiedAt != "" {
			t.Errorf("sample %d did not produce a delivered-only receipt: %s %s", i, raw, why)
			failures++
			continue
		}
		latencies = append(latencies, time.Since(started))
		handoffs = append(handoffs, receipt.Result.Run)
	}
	if len(latencies) != samples {
		t.Fatalf("%d of %d online handoff samples failed", failures, samples)
	}
	slices.Sort(latencies)
	p95 := latencies[(95*len(latencies)+99)/100-1]
	t.Logf("two TLS device clients on independent local Go relay edges, PostgreSQL + JetStream: samples=%d failed=%d min=%s p50=%s p95=%s max=%s",
		samples, failures, latencies[0], latencies[len(latencies)/2-1], p95, latencies[len(latencies)-1])
	if p95 > 2*time.Second {
		t.Errorf("online p95 %s exceeds 2s", p95)
	}
	if owner.workspaceStarts.Load() != 0 {
		t.Fatal("workspace started while auto-start was disabled")
	}

	// Simulate a helper dying after claiming delivery but before it writes the
	// inbox. The restarted helper uses the same origin and durable state. The
	// sender continues on its own relay edge.
	previous := owner.agent
	cfg := previous.cfg
	session, err := previous.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	previous.mu.Lock()
	lease := previous.lease
	previous.mu.Unlock()
	previous.Close()
	interrupted := Submit{ID: "interrupted-workspace-delivery", Targets: []Target{{inbox, "agent.handoff", payload}}}
	sender.must(t, ctx, "/coordinator/submit", interrupted, nil)
	var outstanding struct{ Children []control.Child }
	inboxURL := "/v1/inbox?generation=" + strconv.FormatInt(lease.Generation, 10) + "&session=" + url.QueryEscape(lease.Session)
	if err = previous.remote(ctx, session, http.MethodGet, inboxURL, nil, &outstanding); err != nil || len(outstanding.Children) != 1 {
		t.Fatalf("find interrupted delivery: %v, %d children", err, len(outstanding.Children))
	}
	var claim struct{ Claimed bool }
	if err = previous.remote(ctx, session, http.MethodPost, "/v1/children/"+outstanding.Children[0].ID+"/claim", proof(lease), &claim); err != nil || !claim.Claimed {
		t.Fatalf("claim immediately before simulated helper failure: %v", err)
	}
	owner.agent, err = New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.agent.Close)
	owner.api = owner.agent.Handler()
	owner.waitOnline(t, ctx)
	recovered := sender.completed(t, ctx, interrupted.ID, 1)[inbox]
	if recovered.ID != outstanding.Children[0].ID || recovered.Result["deliveredAt"] == nil {
		t.Fatalf("restarted helper did not recover original claim: %+v", recovered)
	}
	optIn := true
	owner.must(t, ctx, "/tray/resource-update", input{Resource: inbox, AutoStart: &optIn}, nil)
	deadline := time.Now().Add(20 * time.Second)
	for owner.workspaceStarts.Load() < samples+1 && time.Now().Before(deadline) {
		if !wait(ctx, 50*time.Millisecond) {
			t.Fatal(ctx.Err())
		}
	}
	if n := owner.workspaceStarts.Load(); n != samples+1 {
		t.Fatalf("durable handoffs did not resume uniquely: got %d of %d", n, samples+1)
	}
	for _, id := range []string{handoffs[0], handoffs[samples-1]} {
		statusBody, _ := json.Marshal(map[string]string{"run": id})
		var receipt struct {
			Result struct{ Run, DeliveredAt, AcceptedAt, VerifiedAt, Head string }
			Status string
		}
		sender.must(t, ctx, "/tray/send", input{Resource: inbox, Capability: "agent.result", Payload: statusBody}, &receipt)
		if receipt.Status != "completed" || receipt.Result.Run != id || receipt.Result.DeliveredAt == "" ||
			receipt.Result.AcceptedAt == "" || receipt.Result.VerifiedAt == "" || receipt.Result.Head != expected {
			t.Fatalf("missing persisted authenticated lifecycle for %s: %+v", id, receipt)
		}
	}
	// Stable operation IDs reconcile to one handoff even when the sender
	// resubmits and the recipient reconnects before reading the result.
	req := Submit{ID: "retry-after-reconnect", Targets: []Target{{inbox, "agent.handoff", payload}}}
	sender.must(t, ctx, "/coordinator/submit", req, nil)
	first := sender.completed(t, ctx, req.ID, 1)[inbox]
	sender.must(t, ctx, "/coordinator/submit", req, nil)
	replayed := sender.completed(t, ctx, req.ID, 1)[inbox]
	if first.ID != replayed.ID || first.Result["deliveredAt"] != replayed.Result["deliveredAt"] {
		t.Fatal(fmt.Errorf("duplicate delivery did not return original receipt: %v, %v", first, replayed))
	}
	owner.must(t, ctx, "/tray/grant", input{Resource: inbox, Handle: sender.handle, Capability: "agent.handoff", Approval: "ask", MaxUses: 100}, nil)
	req.ID = "workspace-review-required"
	sender.must(t, ctx, "/coordinator/submit", req, nil)
	ask := sender.completed(t, ctx, req.ID, 1)[inbox]
	if ask.Result["deliveredAt"] == nil || ask.Result["acceptedAt"] != nil {
		t.Fatalf("a personal approval must not gate delivery or imply acceptance: %+v", ask)
	}
	var approvals struct{ Approvals []Approval }
	owner.must(t, ctx, "/tray/approvals", input{}, &approvals)
	if !slices.ContainsFunc(approvals.Approvals, func(row Approval) bool { return row.ID == ask.ID }) {
		t.Fatalf("durably delivered workspace handoff not in normal approval queue: %+v", approvals)
	}
	if _, launched := owner.workspaceRuns.Load(ask.ID); launched {
		t.Fatal("unapproved workspace handoff reached the coordinator")
	}
	owner.must(t, ctx, "/tray/approve", input{ID: ask.ID}, nil)
	for {
		if _, launched := owner.workspaceRuns.Load(ask.ID); launched {
			break
		}
		if !wait(ctx, 100*time.Millisecond) {
			t.Fatal("approved workspace handoff did not resume")
		}
	}
	owner.must(t, ctx, "/tray/group-remove", input{Group: group.ID, Handle: sender.handle}, nil)
	req.ID = "departed-workspace-request"
	if _, why := sender.call(t, ctx, "/coordinator/submit", req); why == "" {
		t.Fatal("removed member could still hand off to workspace")
	}
}

func TestWorkspaceHandoffsRecoverOnceAcrossDisruptions(t *testing.T) {
	pilot := testpilot.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	clk := newFakeClock()
	sender := startPeerWithConfig(t, ctx, pilot, 0, "reconnect-sender", func(cfg *Config) {
		cfg.clock = clk
		cfg.Log = slog.Default().With("peer", "sender")
	})
	owner := startPeerWithConfig(t, ctx, pilot, 1, "reconnect-owner", func(cfg *Config) {
		cfg.Log = slog.Default().With("peer", "owner")
	})
	for _, peer := range []*pilotPeer{sender, owner} {
		peer.must(t, ctx, "/tray/login", input{Handle: peer.handle}, nil)
		peer.waitOnline(t, ctx)
	}
	sender.must(t, ctx, "/tray/request", input{Handle: owner.handle}, nil)
	owner.must(t, ctx, "/tray/accept", input{Handle: sender.handle}, nil)
	var group, workspace struct{ ID string }
	owner.must(t, ctx, "/tray/group-create", input{Name: "Reconnect pilot"}, &group)
	owner.must(t, ctx, "/tray/group-add", input{Group: group.ID, Handle: sender.handle}, nil)
	owner.must(t, ctx, "/tray/workspace-create", input{
		Name: "Reconnect pilot", Goal: "Verify interrupted handoffs", Repository: "commander/test",
		Base: "develop", Group: group.ID, Integration: "pull_request",
	}, &workspace)
	const inbox = "reconnect-test-inbox"
	owner.must(t, ctx, "/tray/resource-add", input{ID: inbox, Workspace: workspace.ID, Kind: "agent", Name: "Reconnect inbox", Target: owner.run}, nil)
	for _, action := range []string{"agent.handoff", "agent.result"} {
		owner.must(t, ctx, "/tray/grant", input{Resource: inbox, Handle: sender.handle, Capability: action, Approval: "auto", MaxUses: 20}, nil)
	}
	leaseGeneration := func(a *Agent) int64 {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.lease.Generation
	}
	waitLease := func(t *testing.T, a *Agent, previous int64) {
		t.Helper()
		deadline, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		for leaseGeneration(a) <= previous {
			if !wait(deadline, 50*time.Millisecond) {
				t.Fatalf("device did not recover a lease after generation %d", previous)
			}
		}
	}
	cleanup := t.Cleanup
	cases := []struct {
		name          string
		beforeReceipt bool
		disrupt       func(*testing.T)
	}{
		{"sleep-wake-clock-gap", false, func(t *testing.T) {
			// Model a sleeping sender with the same Go wake detector macOS
			// uses, while retaining its live process and durable journal.
			woke := make(chan bool, 1)
			entered := make(chan struct{})
			go func() {
				close(entered)
				woke <- sender.agent.pause(ctx, "handoff-pilot", time.Minute)
			}()
			<-entered
			if !wait(ctx, 50*time.Millisecond) {
				t.Fatal(ctx.Err())
			}
			clk.sleepMac(10 * time.Minute)
			select {
			case ok := <-woke:
				if !ok {
					t.Fatal("the sender did not wake")
				}
			case <-time.After(3 * wakePoll):
				t.Fatal("wake did not shorten the reconnect wait")
			}
		}},
		{"network-route-change", false, func(t *testing.T) {
			previous := owner.agent
			generation := leaseGeneration(previous)
			previous.Close()
			next, err := prepareAgent(ctx, previous.cfg)
			if err != nil {
				t.Fatal(err)
			}
			cleanup(next.Close)
			nextEdge, err := url.Parse(pilot.Edges[0])
			if err != nil {
				t.Fatal(err)
			}
			// Keep the origin, certificate checks and policy namespace
			// unchanged while the new network path reaches another edge.
			next.http.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, nextEdge.Host)
			}
			next.start()
			owner.agent, owner.api = next, next.Handler()
			waitLease(t, next, generation)
		}},
		{"relay-process-restart", true, func(t *testing.T) {
			beforeSender, beforeOwner := leaseGeneration(sender.agent), leaseGeneration(owner.agent)
			pilot.RestartEdge(0)
			waitLease(t, sender.agent, beforeSender)
			waitLease(t, owner.agent, beforeOwner)
		}},
	}
	const expected = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	payload := json.RawMessage(`{"title":"Reconnect recovery","task":"Verify this revision","expectedHead":"` + expected + `"}`)
	exercised := 0
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exercised++
			disabled, enabled := false, true
			before := owner.workspaceStarts.Load()
			owner.must(t, ctx, "/tray/resource-update", input{Resource: inbox, AutoStart: &disabled}, nil)
			operation := Submit{ID: "reconnect-" + tc.name, Targets: []Target{{inbox, "agent.handoff", payload}}}
			sender.must(t, ctx, "/coordinator/submit", operation, nil)
			if tc.beforeReceipt {
				t.Log("relay committed the submission; interrupting before reading its delivery receipt")
				tc.disrupt(t)
			}
			first := sender.completed(t, ctx, operation.ID, 1)[inbox]
			if first.Result["deliveredAt"] == nil || owner.workspaceStarts.Load() != before {
				t.Fatal("handoff was not delivered and queued before acceptance")
			}
			if !tc.beforeReceipt {
				t.Logf("handoff %s delivered and queued before interruption", first.ID)
				tc.disrupt(t)
			}
			t.Log("transport recovered")
			sender.must(t, ctx, "/coordinator/submit", operation, nil)
			owner.must(t, ctx, "/tray/resource-update", input{Resource: inbox, AutoStart: &enabled}, nil)
			statusBody, _ := json.Marshal(map[string]string{"run": first.ID})
			result := func() map[string]any {
				var reply struct{ Result map[string]any }
				sender.must(t, ctx, "/tray/send", input{Resource: inbox, Capability: "agent.result", Payload: statusBody}, &reply)
				return reply.Result
			}
			deadline, stop := context.WithTimeout(ctx, 8*time.Second)
			defer stop()
			for {
				outcome := result()
				if outcome["state"] == "verified" {
					if outcome["run"] != first.ID || outcome["deliveredAt"] != first.Result["deliveredAt"] ||
						outcome["acceptedAt"] == nil || outcome["verifiedAt"] == nil || outcome["head"] != expected {
						t.Fatalf("wrong authenticated lifecycle: %+v", outcome)
					}
					break
				}
				if !wait(deadline, 200*time.Millisecond) {
					t.Fatalf("operation did not verify after %s: %+v", tc.name, outcome)
				}
			}
			sender.must(t, ctx, "/coordinator/submit", operation, nil)
			after := sender.completed(t, ctx, operation.ID, 1)[inbox]
			if first.ID != after.ID || first.Result["deliveredAt"] != after.Result["deliveredAt"] ||
				owner.workspaceStarts.Load() != before+1 {
				t.Fatalf("recovery changed the receipt or execution count after %s", tc.name)
			}
			t.Logf("%s: original child %s, one coordinator execution, authenticated Delivered/Accepted/Verified", tc.name, first.ID)
		})
	}
	db, err := pgx.Connect(ctx, pilot.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	var children, uses int
	if err := db.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM mp_children WHERE resource=$1 AND action='agent.handoff'),
		(SELECT COALESCE(sum(used), 0) FROM mp_grant_limits WHERE resource=$1 AND action='agent.handoff')`,
		inbox).Scan(&children, &uses); err != nil {
		t.Fatal(err)
	}
	if children != exercised || uses != exercised {
		t.Fatalf("each original handoff must have one child and debit one use: children=%d uses=%d", children, uses)
	}
}
