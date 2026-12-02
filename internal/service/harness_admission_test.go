package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/harness"
)

type harnessAdmissionLauncher struct {
	discoveringLauncher
	beforeCodingCheck func()
}

func (l harnessAdmissionLauncher) CheckFreshClient(client string, _ bool) (string, error) {
	switch strings.ToLower(strings.TrimSpace(client)) {
	case "", "claude", "claude code":
		return "claude", nil
	case "codex":
		return "codex", nil
	}
	return "", nil
}

func (l harnessAdmissionLauncher) CheckCodingClient(string) error {
	if l.beforeCodingCheck != nil {
		l.beforeCodingCheck()
	}
	return nil
}

func (l harnessAdmissionLauncher) WorkerCheckout(string, string, string) (string, error) {
	return "/fixture/remote-project", nil
}

func newHarnessAdmissionFixture(t *testing.T, beforeCodingCheck func()) (*fixture, harnessAdmissionLauncher) {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir(), p: recorder{make(chan LaunchSpec, 10), make(chan string, 10)}}
	launcher := harnessAdmissionLauncher{discoveringLauncher{recorder: f.p}, beforeCodingCheck}
	s := newSectionTestService(launcher)
	var err error
	s.tools, err = newToolBinding(f.dir, ToolSource{})
	if err != nil {
		t.Fatal(err)
	}
	s.hooks = newHookRunner(s, f.dir, s.tools)
	if err := s.load(f.dir); err != nil {
		t.Fatal(err)
	}
	monitor, err := harness.NewMonitor(f.dir, harness.Env{
		Home: t.TempDir(), Now: time.Now, Getenv: func(string) string { return "" },
		Run: func(context.Context, string, []string, ...string) ([]byte, int, error) { return nil, 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(monitor.Close)
	mux := newRouteMux()
	h := &harnessRoutes{}
	h.once.Do(func() { h.monitor = monitor })
	s.agentsState().prepareHarnessGate = h.prepareLaunchGate
	h.register(mux)
	s.registerAgentRoutes(mux)
	s.registerTeamRoutes(mux)
	f.api = mux
	return f, launcher
}

func TestHarnessAdmissionDoesNotGateOriginalSessionReattachment(t *testing.T) {
	f, _ := newHarnessAdmissionFixture(t, nil)
	coordinator := f.run()
	path := "/v1/workers/" + coordinator.ID
	ref := NativeSession{HarnessInstance: "fixture", SessionID: "original"}
	f.call("POST", path+"/state", coordinator.Token, map[string]string{"state": "working"}, 200, "")
	f.call("POST", path+"/native-session", "", map[string]any{
		"harness_instance": ref.HarnessInstance, "session_id": ref.SessionID,
		"provider_binding": strings.Repeat("ab", 32), "peer_capabilities": SessionCapabilities{CanResume: true},
	}, 200, "")
	f.call("POST", path+"/state", coordinator.Token, map[string]string{"state": "completed"}, 200, "")
	setHarnessSettings(f, "codex", false, "gpt-5.5")
	f.call("POST", path+"/reattach", "", reattachRequest{Generation: 1}, 202, "resume")
	resumed := f.launched()
	if resumed.ID != coordinator.ID || resumed.Reattach == nil || resumed.Reattach.Ref != ref || resumed.DefaultModel != "" {
		t.Fatalf("reattachment did not keep the original provider binding: %+v", resumed.Reattach)
	}
}

func setHarnessEnabled(f *fixture, id string, enabled bool) {
	f.t.Helper()
	setHarnessSettings(f, id, enabled, "")
}

func setHarnessSettings(f *fixture, id string, enabled bool, model string) {
	f.t.Helper()
	f.call("PUT", "/v1/harnesses/"+id+"/settings", "", map[string]any{"enabled": enabled, "default_model": model}, 200, "")
}

func expectHarnessDisabled(f *fixture, endpoint, token string, input any, key, id string) {
	f.t.Helper()
	if got := string(f.call("POST", endpoint, token, input, 409, key)); !strings.Contains(got, id) || !strings.Contains(got, "disabled for new runs") {
		f.t.Fatalf("unexpected conflict: %s", got)
	}
	select {
	case <-f.p.starts:
		f.t.Fatal("a rejected launch was dispatched")
	default:
	}
}

func TestHarnessAdmissionUsesCurrentSettingsAndSurvivesRestart(t *testing.T) {
	f, launcher := newHarnessAdmissionFixture(t, nil)
	input := map[string]string{"path": f.dir, "task": "owner launch"}
	f.call("POST", "/v1/runs", "", input, 201, "accepted")
	first := f.launched()
	if first.Client != "claude" {
		t.Fatalf("default launch used %q", first.Client)
	}
	setHarnessEnabled(f, "claude", false)
	expectHarnessDisabled(f, "/v1/runs", "", input, "new", "claude")
	alias := map[string]string{"path": f.dir, "task": "alias launch", "client": "Claude Code"}
	expectHarnessDisabled(f, "/v1/runs", "", alias, "alias", "claude")
	f.call("POST", "/v1/runs", "", input, 200, "accepted")
	f.call("GET", "/v1/runs/"+first.RunID, "", nil, 200, "")
	setHarnessSettings(f, "claude", true, "sonnet")
	f.call("POST", "/v1/runs", "", input, 201, "new")
	if spec := f.launched(); spec.DefaultModel != "sonnet" {
		t.Fatalf("coordinator default model = %q", spec.DefaultModel)
	}
	setHarnessEnabled(f, "claude", false)

	restarted, err := New(f.dir, launcher)
	if err != nil {
		t.Fatal(err)
	}
	f.api = restarted
	expectHarnessDisabled(f, "/v1/runs", "", alias, "cold", "claude")
	setHarnessSettings(f, "claude", true, "haiku")
	f.call("POST", "/v1/runs", "", alias, 201, "restarted")
	if spec := f.launched(); spec.DefaultModel != "haiku" {
		t.Fatalf("restarted coordinator default model = %q", spec.DefaultModel)
	}
}

func TestHarnessAdmissionCoversDelegationAndNewHandoffOnly(t *testing.T) {
	f, _ := newHarnessAdmissionFixture(t, nil)
	anchor := f.run()
	setHarnessEnabled(f, "codex", false)
	delegatePath := "/v1/runs/" + anchor.RunID + "/workers"
	assignment := map[string]string{"name": "worker", "task": "review"}
	expectHarnessDisabled(f, delegatePath, anchor.Token, assignment, "new-worker", "codex")
	setHarnessSettings(f, "codex", true, "gpt-5.5")
	f.call("POST", delegatePath, anchor.Token, assignment, 201, "new-worker")
	if spec := f.launched(); spec.DefaultModel != "gpt-5.5" {
		t.Fatalf("delegated worker default model = %q", spec.DefaultModel)
	}
	setHarnessSettings(f, "claude", false, "sonnet")
	assignment["client"] = "claude"
	assignment["host"] = "lab"
	f.call("POST", delegatePath, anchor.Token, assignment, 201, "separate-host")
	remote := f.launched()
	if remote.Host != "lab" || remote.Worktree != "/fixture/remote-project" || remote.DefaultModel != "" {
		t.Fatalf("remote placement was not retained: %s %s", remote.Host, remote.Worktree)
	}
	path := "/v1/workers/" + anchor.ID
	f.call("POST", path+"/native-session", "", NativeSession{HarnessInstance: "fixture", SessionID: "existing"}, 200, "")
	f.call("POST", path+"/state", anchor.Token, map[string]string{"state": "working"}, 200, "")
	f.call("POST", path+"/control/ready", anchor.Token, struct{}{}, 200, "")
	f.call("POST", path+"/control/finish", anchor.Token, map[string]any{"state": "completed", "stop_reason": "end_turn", "observed_turn_end": true}, 200, "")
	handoff := workspaceHandoffInput{Workspace: "workspace", Anchor: anchor.RunID, Title: "Handoff", Text: "Follow up", ExpiresAt: time.Now().Add(time.Hour), AutoStart: true}
	route := "/v1/network/workspace-handoffs/"
	followed := workspaceHandoffOutput(t, f.call("POST", route+"existing", "", handoff, 202, ""))
	if followed.Worker != anchor.ID || followed.Operation == "" {
		t.Fatalf("existing coordinator did not accept follow-up: %+v", followed)
	}
	handoff.Workspace, handoff.ChatReply = "chat-fixture", true
	// Reply-only handoffs never reuse a coordinator. Use a different anchor
	// because the existing one was reserved for the workspace inbox above.
	setHarnessEnabled(f, "codex", true)
	chatAnchor := f.run()
	setHarnessEnabled(f, "codex", false)
	handoff.Anchor = chatAnchor.RunID
	expectHarnessDisabled(f, route+"fresh-chat", "", handoff, "", "codex")
	f.call("GET", route+"fresh-chat", "", nil, 404, "")
	setHarnessSettings(f, "codex", true, "gpt-5.5")
	f.call("POST", route+"fresh-chat", "", handoff, 202, "")
	if spec := f.launched(); !spec.ChatReplyOnly || spec.DefaultModel != "" {
		t.Fatalf("reply-only handoff got workspace launch options: chat=%t model=%q", spec.ChatReplyOnly, spec.DefaultModel)
	}

	completed := f.run()
	f.call("POST", "/v1/workers/"+completed.ID+"/state", completed.Token, map[string]string{"state": "completed"}, 200, "")
	setHarnessEnabled(f, "codex", false)
	handoff.Anchor, handoff.Workspace, handoff.ChatReply = completed.RunID, "new-workspace", false
	expectHarnessDisabled(f, route+"fresh-handoff", "", handoff, "", "codex")
	f.call("GET", route+"fresh-handoff", "", nil, 404, "")
	setHarnessSettings(f, "codex", true, "gpt-5.5")
	f.call("POST", route+"fresh-handoff", "", handoff, 202, "")
	if spec := f.launched(); !spec.WorkspaceCoordinator || spec.DefaultModel != "gpt-5.5" {
		t.Fatalf("workspace handoff launch options: coordinator=%t model=%q", spec.WorkspaceCoordinator, spec.DefaultModel)
	}
}

func TestHarnessAdmissionRechecksAfterAConcurrentToggle(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	f, _ := newHarnessAdmissionFixture(t, func() {
		close(started)
		<-release
	})
	parent := f.run()
	response := make(chan *httptest.ResponseRecorder, 1)
	body, err := json.Marshal(map[string]string{"name": "coder", "task": "blocked launch", "kind": "coding"})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		w := httptest.NewRecorder()
		request := httptest.NewRequest("POST", "/v1/runs/"+parent.RunID+"/workers", bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+parent.Token)
		f.api.ServeHTTP(w, request)
		response <- w
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("launch did not start its provider checks")
	}
	setHarnessEnabled(f, "codex", false)
	release <- struct{}{}
	select {
	case w := <-response:
		if w.Code != 409 || !strings.Contains(w.Body.String(), "disabled for new runs") {
			t.Fatalf("in-flight launch ignored the stored setting: %d %s", w.Code, w.Body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("launch did not resume after provider checks")
	}
	select {
	case <-f.p.starts:
		t.Fatal("an in-flight rejected launch was dispatched")
	default:
	}
}
