package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"agentcommander/internal/harness"
)

type fixtureCredentialResolver func(context.Context, string) (string, error)

func (resolve fixtureCredentialResolver) ResolveWorkerCredentialProfile(ctx context.Context, id string) (string, error) {
	return resolve(ctx, id)
}

func fixtureCredentialWorker(id string) *Worker {
	return &Worker{
		ID: id, RunID: "r-credential", Role: "worker", Client: "codex", State: "working", Host: "localhost",
		NativeSession:   &NativeSession{HarnessInstance: "local-managed-codex-fixture", SessionID: id},
		ProviderBinding: "fixture-binding-" + id,
		Control:         &WorkerControl{Generation: 1},
	}
}

func TestWorkerCredentialWarningsArePrivateWorkspaceOverlays(t *testing.T) {
	matching := fixtureCredentialWorker("matching")
	otherProfile := fixtureCredentialWorker("other-profile")
	exited := fixtureCredentialWorker("exited")
	exited.ProviderAvailability = providerExited
	stopping := fixtureCredentialWorker("stopping")
	stopping.State = "stopping"
	failedOutput := fixtureCredentialWorker("real-error")
	failedOutput.Error = "Existing worker diagnostic."
	run := &Run{ID: matching.RunID, Status: "running", Workers: []*Worker{matching, otherProfile, exited, stopping, failedOutput}}
	before := make([]Worker, len(run.Workers))
	for i, w := range run.Workers {
		before[i] = *w
	}
	s := newSectionTestService(nil, run)
	if err := s.load(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	const workerToken = "fixture-worker-token"
	s.credentials.Tokens[digest(workerToken)] = matching.ID
	if err := s.persist(); err != nil {
		t.Fatal(err)
	}
	durableBefore, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}

	mux := newRouteMux()
	s.registerAgentRoutes(mux)
	f := &fixture{t: t, api: mux}
	runPath := "/v1/runs/" + run.ID
	assertRun := func(actual Run, warning string) {
		t.Helper()
		if len(actual.Workers) != len(before) {
			t.Fatalf("run workers = %d, want %d", len(actual.Workers), len(before))
		}
		for i, w := range actual.Workers {
			want := before[i]
			if want.ID == matching.ID {
				want.Error = warning
			}
			if w.ID != want.ID || w.Error != want.Error || w.State != want.State || w.ProviderAvailability != want.ProviderAvailability {
				t.Fatalf("worker %d = %s (%s, %s), error %q, want %s (%s, %s), error %q", i,
					w.ID, w.State, w.ProviderAvailability, w.Error, want.ID, want.State, want.ProviderAvailability, want.Error)
			}
		}
	}
	assertGet := func(path, token, warning string) {
		t.Helper()
		var actual Run
		if err := json.Unmarshal(f.call(http.MethodGet, path, token, nil, 200, ""), &actual); err != nil {
			t.Fatal(err)
		}
		assertRun(actual, warning)
	}
	assertSnapshot := func(frame []byte, warning string) {
		t.Helper()
		var event struct {
			Type     string
			Snapshot struct{ Runs []Run }
		}
		if err := json.Unmarshal(bytes.TrimSpace(bytes.TrimPrefix(frame, []byte("data: "))), &event); err != nil {
			t.Fatal(err)
		}
		if event.Type != "STATE_SNAPSHOT" || len(event.Snapshot.Runs) != 1 {
			t.Fatalf("unexpected workspace snapshot: %s", frame)
		}
		assertRun(event.Snapshot.Runs[0], warning)
	}

	sub, snapshot, err := s.subscribeWorkspace(true)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.close()
	assertSnapshot(snapshot, "")
	assertPatch := func(op string, value any) {
		t.Helper()
		select {
		case <-sub.wake:
		default:
			t.Fatal("workspace subscriber missed a credential warning change")
		}
		frame, changed, err := sub.nextFrame()
		if err != nil || !changed {
			t.Fatalf("workspace did not advance: %v", err)
		}
		var event struct {
			Delta []aguiPatch
		}
		if err := json.Unmarshal(bytes.TrimSpace(bytes.TrimPrefix(frame, []byte("data: "))), &event); err != nil {
			t.Fatal(err)
		}
		if len(event.Delta) != 1 || event.Delta[0] != (aguiPatch{Op: op, Path: "/runs/0/workers/0/error", Value: value}) {
			t.Fatalf("unexpected credential warning patch: %s", frame)
		}
	}

	observation := harness.CredentialObservation{Profile: "fixture-observed-profile", State: harness.Unknown}
	resolve := fixtureCredentialResolver(func(_ context.Context, id string) (string, error) {
		switch id {
		case otherProfile.ID:
			return "another-fixture-profile", nil
		case exited.ID, stopping.ID:
			t.Errorf("terminal lookup attempted for ineligible worker %s", id)
		}
		return observation.Profile, nil
	})
	observe := func() workerCredentialObservations { return workerCredentialObservations{Codex: observation} }
	s.refreshCredentialWarnings(observe, resolve, s.credentialWorkers())
	if _, changed, err := sub.nextFrame(); err != nil || changed {
		t.Fatalf("inconclusive status changed the workspace: %v", err)
	}

	observation.State = harness.SignedOut
	s.refreshCredentialWarnings(observe, resolve, s.credentialWorkers())
	const signedOut = "This worker’s Codex profile is signed out. Sign in again from Harnesses."
	assertPatch("add", signedOut)
	assertGet(runPath, "", signedOut)
	assertGet(runPath+"?view=ag-ui", "", signedOut)
	assertGet(runPath, workerToken, "")
	assertGet(runPath+"?view=ag-ui", workerToken, "")
	var list struct{ Runs []Run }
	if err := json.Unmarshal(f.call(http.MethodGet, "/v1/runs", "", nil, 200, ""), &list); err != nil || len(list.Runs) != 1 {
		t.Fatalf("owner run list: %+v (%v)", list, err)
	}
	assertRun(list.Runs[0], signedOut)
	fresh, snapshot, err := s.subscribeWorkspace(false)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.close()
	assertSnapshot(snapshot, signedOut)
	if matching.Error != "" {
		t.Fatalf("warning replaced the durable worker error: %q", matching.Error)
	}
	if err := s.persist(); err != nil {
		t.Fatal(err)
	}
	durableAfter, err := os.ReadFile(s.path)
	if err != nil || !bytes.Equal(durableBefore, durableAfter) {
		t.Fatalf("warning changed state.json: %v", err)
	}
	s.refreshCredentialWarnings(observe, resolve, s.credentialWorkers())
	if _, changed, err := sub.nextFrame(); err != nil || changed {
		t.Fatalf("the same observation advanced the workspace: %v", err)
	}

	s.mu.Lock()
	matching.Telemetry = &WorkerTelemetry{}
	s.notifyConsoleOutput(matching, "", nil)
	s.mu.Unlock()
	frame, advanced, err := sub.nextFrame()
	if err != nil || !advanced || !bytes.Contains(frame, []byte(`/runs/0/workers/0/telemetry`)) ||
		bytes.Contains(frame, []byte(`/runs/0/workers/0/error`)) {
		t.Fatalf("telemetry update did not preserve the projected warning: %s (%v)", frame, err)
	}

	observation.State = harness.Expired
	s.refreshCredentialWarnings(observe, resolve, s.credentialWorkers())
	const expired = "Sign-in for this worker’s Codex profile expired. Sign in again from Harnesses."
	assertPatch("replace", expired)
	assertGet(runPath, "", expired)

	observation.State = harness.SignedIn
	s.refreshCredentialWarnings(observe, resolve, s.credentialWorkers())
	assertPatch("remove", nil)
	assertGet(runPath, "", "")
}

func TestWorkerCredentialWarningDiscardsADisplacedWorker(t *testing.T) {
	w := fixtureCredentialWorker("worker")
	s := newSectionTestService(nil, &Run{ID: w.RunID, Status: "running", Workers: []*Worker{w}})
	observation := harness.CredentialObservation{Profile: "fixture-profile", State: harness.Expired}
	lookup := fixtureCredentialResolver(func(_ context.Context, id string) (string, error) {
		if id != w.ID {
			t.Errorf("unexpected lookup for %s", id)
		}
		if !s.mu.TryLock() {
			t.Error("service mutex was held during the resolver call")
			return observation.Profile, nil
		}
		defer s.mu.Unlock()
		w.NativeSession = &NativeSession{HarnessInstance: w.NativeSession.HarnessInstance, SessionID: "replacement-session"}
		return observation.Profile, nil
	})
	s.refreshCredentialWarnings(func() workerCredentialObservations {
		return workerCredentialObservations{Codex: observation}
	}, lookup, s.credentialWorkers())
	if len(s.agentsState().credentialWarnings) != 0 || s.projectCredentialWarning(w).Error != "" {
		t.Fatal("expired observation attached to a different session after lookup")
	}
}

func TestWorkerCredentialWarningsKeepClaudeAndCodexSeparate(t *testing.T) {
	claude := fixtureCredentialWorker("claude")
	claude.Client, claude.NativeSession.HarnessInstance = "Claude Code", LocalClaudeHarness
	codex := fixtureCredentialWorker("codex")
	remote := fixtureCredentialWorker("remote")
	remote.Client, remote.Host, remote.NativeSession.HarnessInstance = "claude", "remote-host", "ssh-remote-host-claude"
	legacy := fixtureCredentialWorker("legacy")
	legacy.Client, legacy.NativeSession.HarnessInstance = "claude", LegacyClaudeHarness
	s := newSectionTestService(nil, &Run{ID: claude.RunID, Status: "running", Workers: []*Worker{claude, codex, remote, legacy}})
	const profile = "fixture-overlapping-profile"
	observations := workerCredentialObservations{
		Claude: harness.CredentialObservation{Profile: profile, State: harness.Expired},
		Codex:  harness.CredentialObservation{Profile: profile, State: harness.SignedIn},
	}
	observe := func() workerCredentialObservations { return observations }
	lookup := fixtureCredentialResolver(func(_ context.Context, id string) (string, error) {
		if id == remote.ID || id == legacy.ID {
			t.Errorf("terminal lookup for ineligible Claude worker %s", id)
		}
		return profile, nil
	})
	refresh := func() { s.refreshCredentialWarnings(observe, lookup, s.credentialWorkers()) }
	refresh()
	if got := s.projectCredentialWarning(claude).Error; !strings.Contains(got, "Claude Code profile expired") {
		t.Fatalf("Claude warning = %q", got)
	}
	if got := s.projectCredentialWarning(codex).Error; got != "" {
		t.Fatalf("Codex received the Claude warning: %q", got)
	}
	observations.Codex.State = harness.SignedOut
	observations.Claude.State = harness.SignedIn
	refresh()
	if got := s.projectCredentialWarning(claude).Error; got != "" {
		t.Fatalf("Claude warning survived recovery: %q", got)
	}
	if got := s.projectCredentialWarning(codex).Error; !strings.Contains(got, "Codex profile is signed out") {
		t.Fatalf("Codex warning = %q", got)
	}
}
