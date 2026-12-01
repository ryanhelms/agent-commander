package service

import (
	"testing"
	"time"

	"agentcommander.network/hostkit"
)

func TestWorkspaceHandoffReportsManagedChatThrottle(t *testing.T) {
	f := newFixture(t)
	f.call("POST", "/v1/runs", "", map[string]string{"path": f.dir, "client": "codex", "task": "Anchor"}, 201, "")
	anchor := f.launched()
	var err error
	f.api, err = New(f.dir, directReplyLauncher{f.p})
	if err != nil {
		t.Fatal(err)
	}
	route := "/v1/network/workspace-handoffs/codex-throttle"
	in := workspaceHandoffInput{
		Workspace: "chat-test", Anchor: anchor.RunID, Title: "AC Chat reply", Text: "A short question.",
		ChatReply: true, AutoStart: true, ExpiresAt: time.Now().Add(time.Minute),
	}
	f.call("POST", route, "", in, 202, "")
	worker := f.launched()
	path := "/v1/workers/" + worker.ID + "/state"
	f.call("POST", path, worker.Token, map[string]string{"state": "working"}, 200, "")
	f.call("POST", path, worker.Token, map[string]string{"state": "failed", "error": hostkit.ChatProviderThrottled}, 200, "")
	outcome := workspaceHandoffOutput(t, f.call("GET", route, "", nil, 200, ""))
	if outcome.State != "failed" || outcome.Failure != hostkit.ChatProviderThrottled || outcome.Reply != "" {
		t.Fatalf("unexpected throttled result: %+v", outcome)
	}
}
