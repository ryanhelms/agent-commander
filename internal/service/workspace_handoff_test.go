package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func workspaceHandoffOutput(t *testing.T, body []byte) workspaceHandoffStatus {
	t.Helper()
	var result workspaceHandoffStatus
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestWorkspaceHandoffManualStartKeepsAutoStartOff(t *testing.T) {
	f := newFixture(t)
	anchor := f.run()
	f.call("POST", "/v1/workers/"+anchor.ID+"/state", anchor.Token, map[string]string{"state": "completed"}, 200, "")
	in := workspaceHandoffInput{Workspace: "workspace", Anchor: anchor.RunID, Title: "Handoff", Text: "Check checkout.", ExpiresAt: time.Now().Add(time.Hour)}
	route := "/v1/network/workspace-handoffs/"
	assertWaiting := func(id string) {
		t.Helper()
		var body struct{ Code string }
		if err := json.Unmarshal(f.call("POST", route+id, "", in, 409, ""), &body); err != nil || body.Code != "workspace_auto_start_disabled" {
			t.Fatalf("unselected handoff %s was not left for the owner: %+v, %v", id, body, err)
		}
		f.call("GET", route+id, "", nil, 404, "")
	}
	assertWaiting("older")
	in.ManualStart = true
	started := workspaceHandoffOutput(t, f.call("POST", route+"selected", "", in, 202, ""))
	worker := f.launched()
	if started.Run != worker.RunID {
		t.Fatalf("selected handoff did not start its coordinator: %+v", started)
	}
	path := "/v1/workers/" + worker.ID
	f.call("POST", path+"/state", worker.Token, map[string]string{"state": "working"}, 200, "")
	f.call("POST", path+"/control/ready", worker.Token, struct{}{}, 200, "")
	f.call("POST", path+"/control/finish", worker.Token, map[string]string{"state": "completed"}, 200, "")
	in.ManualStart = false
	assertWaiting("older")
	assertWaiting("newer")
	in.AutoStart = true
	followed := workspaceHandoffOutput(t, f.call("POST", route+"older", "", in, 202, ""))
	if followed.Run != started.Run || followed.Operation == "" {
		t.Fatalf("explicitly enabling Auto-start did not resume normal scheduling: %+v", followed)
	}
}

func TestWorkspaceHandoffAutoStartAndReplay(t *testing.T) {
	f := newFixture(t)
	anchor := f.run()
	route := "/v1/network/workspace-handoffs/child-one"
	in := workspaceHandoffInput{Workspace: "workspace", Anchor: anchor.RunID, Title: "Review", Text: "Review the patch.", CaptureReply: true, ExpiresAt: time.Now().Add(time.Hour)}
	f.call("GET", route, anchor.Token, nil, 403, "")
	f.call("POST", route, anchor.Token, in, 403, "")
	f.call("POST", route, "", in, 409, "")
	// A busy coordinator is never bypassed by starting another one.
	in.AutoStart = true
	f.call("POST", route, "", in, 409, "")
	f.call("POST", "/v1/workers/"+anchor.ID+"/state", anchor.Token, map[string]string{"state": "completed"}, 200, "")
	in.AutoStart = false
	f.call("POST", route, "", in, 409, "")
	in.AutoStart = true
	queued := workspaceHandoffOutput(t, f.call("POST", route, "", in, 202, ""))
	worker := f.launched()
	if !worker.WorkspaceCoordinator || worker.RunID != queued.Run || worker.ID != queued.Worker || worker.Path != anchor.Path ||
		queued.State != "queued" || queued.AcceptedAt != "" || queued.VerifiedAt != "" {
		t.Fatalf("incorrect startup receipt: %+v", queued)
	}
	checkProject := func() {
		t.Helper()
		var original, handoff Run
		if err := json.Unmarshal(f.call("GET", "/v1/runs/"+anchor.RunID, "", nil, 200, ""), &original); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(f.call("GET", "/v1/runs/"+worker.RunID, "", nil, 200, ""), &handoff); err != nil {
			t.Fatal(err)
		}
		if original.ProjectID == "" || handoff.ProjectID != original.ProjectID {
			t.Fatalf("handoff project %q differs from anchor project %q", handoff.ProjectID, original.ProjectID)
		}
	}
	checkProject()
	restarted, err := New(f.dir, f.p)
	if err != nil {
		t.Fatal(err)
	}
	f.api = restarted
	checkProject()
	in.AutoStart = false
	replay := workspaceHandoffOutput(t, f.call("POST", route, "", in, 200, ""))
	if replay != queued {
		t.Fatalf("replayed receipt after restart changed: %+v", replay)
	}
	select {
	case <-f.p.starts:
		t.Fatal("handoff replay started a second coordinator")
	default:
	}
	in.Text = "different intent"
	f.call("POST", route, "", in, 409, "")
	work := "/v1/workers/" + worker.ID
	f.call("POST", work+"/state", worker.Token, map[string]string{"state": "working"}, 200, "")
	f.call("POST", work+"/control/ready", worker.Token, struct{}{}, 200, "")
	accepted := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, ""))
	if accepted.State != "accepted" || accepted.AcceptedAt == "" || accepted.VerifiedAt != "" {
		t.Fatalf("worker claim was not recorded separately: %+v", accepted)
	}
	f.call("POST", work+"/result", worker.Token, map[string]string{"result": "pong"}, 200, "")
	f.call("POST", work+"/control/finish", worker.Token, map[string]string{"state": "completed"}, 200, "")
	f.call("POST", work+"/control/finish", worker.Token, map[string]string{"state": "completed"}, 200, "")
	done := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, ""))
	if done.State != "unverified" || done.Failure != "missing_evidence" ||
		done.AcceptedAt != accepted.AcceptedAt || done.VerifiedAt != "" || done.Reply != "pong" {
		t.Fatalf("expected an exact completed-turn reply without checkout verification: %+v", done)
	}
}

func TestWorkspaceHandoffAutoStartRegistersOriginalClaudeSession(t *testing.T) {
	f := newFixture(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = f.dir
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	git("init")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "expected")
	head := git("rev-parse", "HEAD")

	f.call("POST", "/v1/runs", "", map[string]string{"path": f.dir, "client": "claude", "task": "Anchor the handoff"}, 201, "")
	anchor := f.launched()
	anchorPath := "/v1/workers/" + anchor.ID
	anchorSession := NativeSession{HarnessInstance: LocalClaudeHarness, SessionID: "anchor-session"}
	f.call("POST", anchorPath+"/native-session", "", anchorSession, 200, "")
	f.call("POST", anchorPath+"/state", anchor.Token, map[string]string{"state": "working"}, 200, "")
	f.call("POST", anchorPath+"/control/ready", anchor.Token, map[string]any{"provider_session": anchorSession}, 409, "")
	f.call("POST", anchorPath+"/state", anchor.Token, map[string]string{"state": "completed"}, 200, "")

	route := "/v1/network/workspace-handoffs/claude-child"
	in := workspaceHandoffInput{Workspace: "workspace", Anchor: anchor.RunID, Title: "Read revision", Text: "Read the checkout revision.",
		ExpectedHead: head, AutoStart: true, ExpiresAt: time.Now().Add(time.Hour)}
	f.call("POST", route, "", in, 202, "")
	worker := f.launched()
	path := "/v1/workers/" + worker.ID
	session := NativeSession{HarnessInstance: LocalClaudeHarness, SessionID: "handoff-session"}
	ready := map[string]any{"provider_session": session}
	f.call("POST", path+"/state", worker.Token, map[string]string{"state": "working"}, 200, "")
	f.call("POST", path+"/control/ready", worker.Token, ready, 409, "") // The local owner has not bound a session.
	f.call("POST", path+"/native-session", "", session, 200, "")
	f.call("POST", path+"/control/ready", anchor.Token, ready, 403, "")
	f.call("POST", path+"/control/ready", worker.Token, map[string]any{"provider_session": anchorSession}, 409, "")
	f.call("POST", path+"/control/ready", worker.Token, map[string]any{"provider_session": session, "idle": true}, 409, "")
	var control WorkerControl
	if err := json.Unmarshal(f.call("POST", path+"/control/ready", worker.Token, ready, 200, ""), &control); err != nil ||
		control.Generation != 1 || control.ActiveTurnID != "initial-"+worker.ID {
		t.Fatalf("first Claude control registration did not bind the initial turn: %+v, %v", control, err)
	}

	accepted := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, ""))
	if accepted.State != "accepted" || accepted.AcceptedAt == "" || accepted.VerifiedAt != "" {
		t.Fatalf("missing accepted milestone: %+v", accepted)
	}
	f.call("POST", path+"/control/finish", worker.Token, map[string]string{"state": "completed", "stop_reason": "end_turn"}, 200, "")
	verified := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, ""))
	if verified.State != "verified" || verified.Head != head || verified.VerifiedAt == "" || verified.AcceptedAt != accepted.AcceptedAt {
		t.Fatalf("missing verification from the managed Claude turn: %+v", verified)
	}
}

func TestWorkspaceHandoffPreservesDeveloperControlAndVerifiesExactTurn(t *testing.T) {
	f := newFixture(t)
	anchor := f.run()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = anchor.Path
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, data)
		}
		return strings.TrimSpace(string(data))
	}
	git("init")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "expected")
	head := git("rev-parse", "HEAD")
	f.call("POST", "/v1/workers/"+anchor.ID+"/state", anchor.Token, map[string]string{"state": "completed"}, 200, "")
	in := workspaceHandoffInput{Workspace: "workspace", Anchor: anchor.RunID, Title: "Handoff", Text: "Check checkout.",
		AutoStart: true, ExpectedHead: head, ExpiresAt: time.Now().Add(time.Hour)}
	start := "/v1/network/workspace-handoffs/start"
	f.call("POST", start, "", in, 202, "")
	worker := f.launched()
	path := "/v1/workers/" + worker.ID
	f.call("POST", path+"/state", worker.Token, map[string]string{"state": "working"}, 200, "")
	ready := path + "/control/ready"
	session := NativeSession{HarnessInstance: LocalClaudeHarness, SessionID: "handoff-coordinator"}
	registration := map[string]any{"provider_session": session, "session_capabilities": SessionCapabilities{CanInterrupt: true}}
	f.call("POST", ready, worker.Token, registration, 409, "")
	f.call("POST", path+"/native-session", "", session, 200, "")
	f.call("POST", ready, anchor.Token, registration, 403, "")
	f.call("POST", ready, worker.Token, map[string]any{"provider_session": NativeSession{
		HarnessInstance: LocalClaudeHarness, SessionID: "different-session",
	}}, 409, "")
	f.call("POST", ready, worker.Token, map[string]any{"provider_session": session, "idle": true}, 409, "")
	f.call("POST", ready, worker.Token, registration, 200, "")
	f.call("POST", ready, worker.Token, registration, 200, "")
	f.call("POST", path+"/control/finish", worker.Token, map[string]any{
		"state": "completed", "stop_reason": "end_turn", "observed_turn_end": true,
	}, 200, "")
	first := workspaceHandoffOutput(t, f.call("GET", start, "", nil, 200, ""))
	if first.State != "verified" || first.Head != head || first.AcceptedAt == "" || first.VerifiedAt == "" {
		t.Fatalf("first Claude workspace turn did not verify: %+v", first)
	}
	route := "/v1/network/workspace-handoffs/child-two"
	f.call("POST", path+"/control", "", map[string]any{"held": true, "generation": 1}, 200, "")
	f.call("POST", route, "", in, 409, "")
	f.call("POST", path+"/control", "", map[string]any{"held": false, "generation": 2}, 200, "")
	queued := workspaceHandoffOutput(t, f.call("POST", route, "", in, 202, ""))
	if queued.Run != worker.RunID || queued.Worker != worker.ID || queued.Operation == "" || queued.State != "queued" || queued.AcceptedAt != "" {
		t.Fatalf("handoff failed to target the original idle coordinator: %+v", queued)
	}
	f.call("POST", "/v1/network/workspace-handoffs/child-three", "", in, 409, "")
	oldControl := "/messages/" + queued.Operation + "/claim"
	f.call("POST", path+"/control", "", map[string]any{"held": true, "generation": 3}, 200, "")
	f.call("POST", path+oldControl, worker.Token, struct{}{}, 409, "")
	cancelled := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, ""))
	if cancelled.State != "failed" || cancelled.Failure != "developer_control_changed" || cancelled.AcceptedAt != "" {
		t.Fatalf("developer takeover let a workspace turn survive its original generation: %+v", cancelled)
	}
	f.call("POST", path+"/control", "", map[string]any{"held": false, "generation": 4}, 200, "")
	f.call("POST", path+oldControl, worker.Token, struct{}{}, 409, "")
	route = "/v1/network/workspace-handoffs/child-three"
	queued = workspaceHandoffOutput(t, f.call("POST", route, "", in, 202, ""))
	f.call("POST", path+"/messages/"+queued.Operation+"/claim", worker.Token, struct{}{}, 200, "")
	before := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, ""))
	if before.State != "accepted" || before.AcceptedAt == "" || before.VerifiedAt != "" {
		t.Fatalf("claim became verified prematurely: %+v", before)
	}
	f.call("POST", path+"/control/finish", worker.Token, map[string]string{"state": "completed", "message_id": "wrong-message"}, 409, "")
	f.call("POST", path+"/control/finish", worker.Token, map[string]string{"state": "completed", "message_id": queued.Operation}, 200, "")
	done := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, ""))
	if done.State != "verified" || done.Head != head || done.VerifiedAt == "" || done.AcceptedAt != before.AcceptedAt {
		t.Fatalf("missing proof from exact completed handoff: %+v", done)
	}
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "later")
	preserved := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, ""))
	if preserved != done {
		t.Fatalf("later checkout change rewrote completed evidence: %+v", preserved)
	}
}

func TestWorkspaceHandoffConcurrentAutoStartReservesOneCoordinator(t *testing.T) {
	f := newFixture(t)
	anchor := f.run()
	f.call("POST", "/v1/workers/"+anchor.ID+"/state", anchor.Token, map[string]string{"state": "completed"}, 200, "")
	in := workspaceHandoffInput{Workspace: "workspace", Anchor: anchor.RunID, Title: "Handoff", Text: "Check checkout.", AutoStart: true, ExpiresAt: time.Now().Add(time.Hour)}
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	result := make(chan int, 2)
	for _, id := range []string{"child-a", "child-b"} {
		go func(id string) {
			<-ready
			rec := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/v1/network/workspace-handoffs/"+id, bytes.NewReader(body))
			f.api.ServeHTTP(rec, request)
			result <- rec.Code
		}(id)
	}
	close(ready)
	first, second := <-result, <-result
	if !((first == http.StatusAccepted && second == http.StatusConflict) ||
		(first == http.StatusConflict && second == http.StatusAccepted)) {
		t.Fatalf("concurrent handoffs did not reserve exactly one coordinator: %d / %d", first, second)
	}
	f.launched()
	select {
	case <-f.p.starts:
		t.Fatal("concurrent handoffs started two coordinators")
	default:
	}
}

func TestWorkspaceHandoffRejectsExpiredClaimAndReleasesInbox(t *testing.T) {
	f := newFixture(t)
	anchor := f.run()
	f.call("POST", "/v1/workers/"+anchor.ID+"/state", anchor.Token, map[string]string{"state": "completed"}, 200, "")
	in := workspaceHandoffInput{Workspace: "workspace", Anchor: anchor.RunID, Title: "Handoff", Text: "Check checkout.",
		AutoStart: true, ExpiresAt: time.Now().Add(time.Hour)}
	f.call("POST", "/v1/network/workspace-handoffs/start", "", in, 202, "")
	worker := f.launched()
	path := "/v1/workers/" + worker.ID
	f.call("POST", path+"/state", worker.Token, map[string]string{"state": "working"}, 200, "")
	f.call("POST", path+"/control/ready", worker.Token, struct{}{}, 200, "")
	f.call("POST", path+"/control/finish", worker.Token, map[string]string{"state": "completed"}, 200, "")

	route := "/v1/network/workspace-handoffs/short-lived"
	in.ExpiresAt = time.Now().Add(time.Second)
	send := workspaceHandoffOutput(t, f.call("POST", route, "", in, 202, ""))
	<-time.After(time.Until(in.ExpiresAt))
	f.call("POST", path+"/messages/"+send.Operation+"/claim", worker.Token, struct{}{}, 409, "")
	expired := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, ""))
	if expired.State != "failed" || expired.Failure != "handoff_expired" || expired.AcceptedAt != "" {
		t.Fatalf("expired handoff acquired an admission: %+v", expired)
	}
	replay := workspaceHandoffOutput(t, f.call("POST", route, "", in, 200, ""))
	if replay != expired {
		t.Fatalf("expiry failure was lost on replay: %+v", replay)
	}
	in.ExpiresAt = time.Now().Add(time.Hour)
	f.call("POST", "/v1/network/workspace-handoffs/following", "", in, 202, "")
}

type directReplyLauncher struct{ recorder }

func (directReplyLauncher) CheckClient(string) error {
	return errors.New("the fixture has no ACP adapter")
}

func (directReplyLauncher) CheckChatReplyClient(string) error { return nil }

func TestWorkspaceHandoffChatReplyStartsSeparateTextOnlyTurn(t *testing.T) {
	f := newFixture(t)
	f.call("POST", "/v1/runs", "", map[string]string{"path": f.dir, "client": "claude", "task": "Anchor"}, 201, "")
	anchor := f.launched()
	var err error
	f.api, err = New(f.dir, directReplyLauncher{f.p})
	if err != nil {
		t.Fatal(err)
	}
	route := "/v1/network/workspace-handoffs/chat-question"
	input := workspaceHandoffInput{Workspace: "chat-test", Anchor: anchor.RunID, Title: "AC Chat reply",
		Text: "Previous AC Chat message from this mailbox (context only):\n" + strings.Repeat("<", ManagedChatReplyMaxBytes) +
			"\n\nFollow-up question:\n" + strings.Repeat("<", (64<<10)-len("Why does ice float?")) + "Why does ice float?", ChatReply: true, AutoStart: true, ExpiresAt: time.Now().Add(time.Minute)}
	f.call("POST", route, anchor.Token, input, 403, "")
	started := workspaceHandoffOutput(t, f.call("POST", route, "", input, 202, ""))
	worker := f.launched()
	if !worker.ChatReplyOnly || worker.WorkspaceCoordinator || worker.RunID == anchor.RunID || worker.ID != started.Worker || worker.Task != input.Text {
		t.Fatalf("chat started on a regular coordinator: %+v", started)
	}
	path := "/v1/workers/" + worker.ID
	f.call("POST", path+"/state", worker.Token, map[string]string{"state": "working"}, 200, "")
	f.call("POST", path+"/result", worker.Token, map[string]string{"result": "Ice is less dense than liquid water."}, 200, "")
	if active := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, "")); active.Reply != "" {
		t.Fatal("reply was published before turn completion")
	}
	f.call("POST", path+"/state", worker.Token, map[string]string{"state": "completed"}, 200, "")
	done := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, ""))
	if done.State != "completed" || done.Reply != "Ice is less dense than liquid water." {
		t.Fatalf("missing completed text reply: %+v", done)
	}
	replay := workspaceHandoffOutput(t, f.call("POST", route, "", input, 200, ""))
	if replay != done {
		t.Fatalf("chat reservation replay changed: %+v", replay)
	}
}

func TestWorkspaceHandoffChatReplyUsesSelectedProviderWithoutAnchor(t *testing.T) {
	f := newFixture(t)
	var err error
	f.api, err = New(f.dir, directReplyLauncher{f.p})
	if err != nil {
		t.Fatal(err)
	}
	for _, client := range []string{"claude", "codex"} {
		route := "/v1/network/workspace-handoffs/chat-" + client
		input := workspaceHandoffInput{Workspace: "chat-test", ChatClient: client, Title: "AC Chat reply",
			Text: "Why does ice float?", ChatReply: true, AutoStart: true, ExpiresAt: time.Now().Add(time.Minute)}
		started := workspaceHandoffOutput(t, f.call("POST", route, "", input, 202, ""))
		worker := f.launched()
		if worker.Client != client || !worker.ChatReplyOnly || worker.WorkspaceCoordinator ||
			worker.Path != filepath.Join(f.dir, "chat-replies") || worker.ID != started.Worker || worker.Task != input.Text {
			t.Fatalf("chat started outside its isolated reply path: %+v", worker)
		}
		f.call("POST", "/v1/network/workspace-handoffs/chat-worker-attempt", worker.Token, input, 403, "")
		path := "/v1/workers/" + worker.ID
		f.call("POST", path+"/state", worker.Token, map[string]string{"state": "working"}, 200, "")
		f.call("POST", path+"/result", worker.Token, map[string]string{"result": "Ice is less dense than liquid water."}, 200, "")
		f.call("POST", path+"/state", worker.Token, map[string]string{"state": "completed"}, 200, "")
		done := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, ""))
		if done.State != "completed" || done.Reply != "Ice is less dense than liquid water." {
			t.Fatalf("missing completed text reply: %+v", done)
		}
		replay := workspaceHandoffOutput(t, f.call("POST", route, "", input, 200, ""))
		if replay != done {
			t.Fatalf("chat reservation replay changed: %+v", replay)
		}
		if client == "claude" {
			input.ChatClient = "codex"
			f.call("POST", route, "", input, 409, "")
		}
		select {
		case <-f.p.starts:
			t.Fatal("replaying the request started another provider")
		default:
		}
	}
}

func TestWorkspaceHandoffChatProviderRequiresReplyOnlyMode(t *testing.T) {
	f := newFixture(t)
	valid := workspaceHandoffInput{Workspace: "chat-test", ChatClient: "codex", Title: "AC Chat reply",
		Text: "Why does ice float?", ChatReply: true, AutoStart: true, ExpiresAt: time.Now().Add(time.Minute)}
	for name, change := range map[string]func(*workspaceHandoffInput){
		"ordinary":    func(in *workspaceHandoffInput) { in.ChatReply = false },
		"no start":    func(in *workspaceHandoffInput) { in.AutoStart = false },
		"manual":      func(in *workspaceHandoffInput) { in.ManualStart = true },
		"capture":     func(in *workspaceHandoffInput) { in.CaptureReply = true },
		"anchor":      func(in *workspaceHandoffInput) { in.Anchor = "existing-project" },
		"checkout":    func(in *workspaceHandoffInput) { in.ExpectedHead = strings.Repeat("a", 40) },
		"workspace":   func(in *workspaceHandoffInput) { in.Workspace = "ordinary-inbox" },
		"unsupported": func(in *workspaceHandoffInput) { in.ChatClient = "custom" },
	} {
		t.Run(name, func(t *testing.T) {
			in := valid
			change(&in)
			f.call("POST", "/v1/network/workspace-handoffs/chat-invalid", "", in, 400, "")
		})
	}
	select {
	case <-f.p.starts:
		t.Fatal("an invalid request started a provider")
	default:
	}
}

func TestReplyOnlyHandoffDoesNotRunProjectHooks(t *testing.T) {
	s := &service{}
	req := httptest.NewRequest(http.MethodPost, "/v1/network/workspace-handoffs/chat-test", nil)
	if _, ok := s.handoffHookSubject(req, []byte(`{"chatReply":true,"text":"Untrusted peer text"}`)); ok {
		t.Fatal("reply-only text was sent to project hooks")
	}
	if _, ok := s.handoffHookSubject(req, []byte(`{"chatClient":"codex","text":"Untrusted peer text"}`)); ok {
		t.Fatal("invalid provider-driven chat request was sent to project hooks")
	}
}

func TestWorkspaceHandoffKeepsMultibyteManagedReply(t *testing.T) {
	text := strings.Repeat("🌐", 1300)
	worker := &Worker{ID: "reply-worker", Result: text}
	handoff := &workspaceHandoff{workspaceHandoffStatus: workspaceHandoffStatus{State: "accepted", Worker: worker.ID}, ChatReply: true}
	svc := newSectionTestService(nil)
	svc.teamsState().WorkspaceHandoffs = map[string]*workspaceHandoff{"reply": handoff}
	svc.finishWorkspaceHandoff(t.Context(), "reply", worker, "completed", "end_turn")
	if handoff.State != "completed" || handoff.Reply != text {
		t.Fatalf("handoff state %q, %d reply bytes, failure %q", handoff.State, len(handoff.Reply), handoff.Failure)
	}
}
