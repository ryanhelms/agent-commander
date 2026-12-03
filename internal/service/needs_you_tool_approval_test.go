package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/toolregistry"
)

type toolCallResult struct {
	code int
	body []byte
}

// startToolCall posts a scoped tool call that may wait, and returns its
// answer on a channel.
func (f *fixture) startToolCall(ctx context.Context, w LaunchSpec, args string) <-chan toolCallResult {
	data, _ := json.Marshal(toolregistry.Invocation{ID: "acme.test.note_create", Version: 1, Arguments: json.RawMessage(args)})
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/runs/"+w.RunID+"/workers/"+w.ID+"/tools/calls", bytes.NewReader(data))
	r.Header.Set("Authorization", "Bearer "+w.Token)
	done := make(chan toolCallResult, 1)
	go func() {
		recorder := httptest.NewRecorder()
		f.api.ServeHTTP(recorder, r)
		done <- toolCallResult{recorder.Code, recorder.Body.Bytes()}
	}()
	return done
}

// pendingApproval waits for the run's tool_approval request with the given
// status and returns it.
func (f *fixture) pendingApproval(w LaunchSpec, status string, skip map[string]bool) Question {
	f.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var run Run
		if err := json.Unmarshal(f.call("GET", "/v1/runs/"+w.RunID, "", nil, http.StatusOK, ""), &run); err != nil {
			f.t.Fatal(err)
		}
		for _, q := range run.Requests {
			if q.Kind == ToolApprovalKind && q.Status == status && !skip[q.ID] {
				return *q
			}
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("no %s tool approval in %+v", status, run.Requests)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func refusalOf(t *testing.T, result toolCallResult) ToolRefusal {
	t.Helper()
	var refusal ToolRefusal
	if result.code != http.StatusOK || json.Unmarshal(result.body, &refusal) != nil {
		t.Fatalf("call answered %d: %s", result.code, result.body)
	}
	return refusal
}

func receive(t *testing.T, done <-chan toolCallResult) toolCallResult {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(5 * time.Second):
		t.Fatal("the tool call did not return")
		return toolCallResult{}
	}
}

// The plan's acceptance check for item 6.4: a write call waits for approval,
// and a refusal reaches the agent as data. Only the local owner approves,
// and an approval runs the tool once.
func TestWriteToolCallWaitsForTheOwner(t *testing.T) {
	var calls atomic.Int32
	f := newToolFixture(t, writeTool(&calls), echoTool())
	replaceFile(t, filepath.Join(f.dir, "tool-grants.json"),
		`{"projects":[{"path":"`+f.dir+`","tools":{"acme.test.note_create":1,"acme.test.echo":1}}]}`)
	coordinator := f.run()

	done := f.startToolCall(context.Background(), coordinator, `{"text":"hello"}`)
	q := f.pendingApproval(coordinator, "pending", nil)
	if q.WorkerID != coordinator.ID || q.ToolCall == nil || q.ToolCall.Tool != "acme.test.note_create" || q.ToolCall.Version != 1 ||
		string(q.ToolCall.Arguments) != `{"text":"hello"}` || q.ToolCall.Digest == "" || q.ToolCall.Presentation != nil || len(q.Choices) != 2 {
		t.Fatalf("approval request %+v", q)
	}
	select {
	case result := <-done:
		t.Fatalf("the write call returned before approval: %d %s", result.code, result.body)
	case <-time.After(100 * time.Millisecond):
	}
	if calls.Load() != 0 {
		t.Fatal("the write tool ran before approval")
	}

	// Never the calling worker, and never an answer outside the choices.
	f.call("POST", "/v1/requests/"+q.ID+"/reply", coordinator.Token, map[string]string{"answer": "allow"}, http.StatusForbidden, "")
	f.call("POST", "/v1/workers/"+coordinator.ID+"/questions/"+q.ID+"/withdraw", coordinator.Token, nil, http.StatusConflict, "")
	f.call("POST", "/v1/requests/"+q.ID+"/reply", "", map[string]string{"answer": "yes"}, http.StatusBadRequest, "")
	// Never a device request made for a relay peer, on either reply route.
	for _, path := range []string{"/v1/requests/" + q.ID + "/reply", "/v1/ag-ui/workers/" + coordinator.ID + "/requests/" + q.ID + "/reply"} {
		body, _ := json.Marshal(map[string]string{"answer": "allow"})
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		r.Header.Set(deviceHeader, "friend@example")
		recorder := httptest.NewRecorder()
		f.api.ServeHTTP(recorder, r)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("a device request to %s answered %d: %s", path, recorder.Code, recorder.Body)
		}
	}
	f.call("POST", "/v1/ag-ui/workers/"+coordinator.ID+"/requests/"+q.ID+"/reply", "", map[string]string{"answer": "allow"}, http.StatusOK, "")

	result := receive(t, done)
	if result.code != http.StatusOK || string(bytes.TrimSpace(result.body)) != `{"created":"hello"}` || calls.Load() != 1 {
		t.Fatalf("approved call answered %d %s after %d runs", result.code, result.body, calls.Load())
	}
	// The approval is spent: replying again changes nothing and runs nothing.
	f.call("POST", "/v1/requests/"+q.ID+"/reply", "", map[string]string{"answer": "allow"}, http.StatusOK, "")
	if calls.Load() != 1 {
		t.Fatal("a second reply ran the tool again")
	}

	// The same call again is a new request; a refusal is the call's result.
	done = f.startToolCall(context.Background(), coordinator, `{"text":"hello"}`)
	next := f.pendingApproval(coordinator, "pending", map[string]bool{q.ID: true})
	if next.ID == q.ID || next.ToolCall.Digest != q.ToolCall.Digest {
		t.Fatalf("repeated call request %+v, first %+v", next, q)
	}
	f.call("POST", "/v1/requests/"+next.ID+"/reply", "", map[string]string{"answer": "deny"}, http.StatusOK, "")
	refusal := refusalOf(t, receive(t, done))
	if refusal.Refused.By != "person" || refusal.Refused.Request != next.ID || refusal.Refused.Reason == "" || calls.Load() != 1 {
		t.Fatalf("refusal %+v after %d runs", refusal, calls.Load())
	}

	// A read tool answers at once, as before, and asks nobody.
	f.callEcho(coordinator, http.StatusOK)
	var run Run
	if err := json.Unmarshal(f.call("GET", "/v1/runs/"+coordinator.RunID, "", nil, http.StatusOK, ""), &run); err != nil || len(run.Requests) != 2 {
		t.Fatalf("a read call asked for approval: %+v, %v", run.Requests, err)
	}
}

// No write happens when nobody answers in time, when the caller leaves, or
// after a restart.
func TestWriteToolApprovalEndsWithoutWriting(t *testing.T) {
	previous := toolApprovalWait
	toolApprovalWait = 200 * time.Millisecond
	t.Cleanup(func() { toolApprovalWait = previous })
	var calls atomic.Int32
	f := newToolFixture(t, writeTool(&calls))
	grantWriteTool(t, f.dir)
	coordinator := f.run()

	refusal := refusalOf(t, receive(t, f.startToolCall(context.Background(), coordinator, `{"text":"late"}`)))
	expired := f.pendingApproval(coordinator, "cancelled", nil)
	if refusal.Refused.By != "expired" || refusal.Refused.Request != expired.ID {
		t.Fatalf("expired refusal %+v", refusal)
	}
	f.call("POST", "/v1/requests/"+expired.ID+"/reply", "", map[string]string{"answer": "allow"}, http.StatusConflict, "")

	toolApprovalWait = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	done := f.startToolCall(ctx, coordinator, `{"text":"restart"}`)
	pending := f.pendingApproval(coordinator, "pending", nil)

	// A new service over the same state, as after a restart, cancels it.
	restarted, err := New(f.dir, f.p, writeTool(&calls))
	if err != nil {
		t.Fatal(err)
	}
	after := &fixture{t: t, dir: f.dir, api: restarted, p: f.p}
	after.pendingApproval(coordinator, "cancelled", map[string]bool{expired.ID: true})
	after.call("POST", "/v1/requests/"+pending.ID+"/reply", "", map[string]string{"answer": "allow"}, http.StatusConflict, "")

	// The caller leaving ends the wait in the first service.
	cancel()
	receive(t, done)
	if calls.Load() != 0 {
		t.Fatalf("the write tool ran %d times", calls.Load())
	}
}

func TestWriteToolApprovalCannotOutliveGrantChange(t *testing.T) {
	var calls atomic.Int32
	f := newToolFixture(t, writeTool(&calls))
	grantWriteTool(t, f.dir)
	worker := f.run()
	done := f.startToolCall(context.Background(), worker, `{"text":"hello"}`)
	request := f.pendingApproval(worker, "pending", nil)
	replaceFile(t, filepath.Join(f.dir, "tool-grants.json"), `{"projects":[]}`)
	f.call("POST", "/v1/requests/"+request.ID+"/reply", "", map[string]string{"answer": "allow"}, http.StatusOK, "")
	result := receive(t, done)
	if result.code != http.StatusForbidden || calls.Load() != 0 {
		t.Fatalf("revoked approval returned %d after %d writes", result.code, calls.Load())
	}
}

func TestWriteToolRevokedDuringIODoesNotImplyRollback(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	tool := writeTool(&calls)
	tool.Run = func(context.Context, toolregistry.Scope, map[string]any) (json.RawMessage, error) {
		calls.Add(1)
		close(started)
		<-release
		return json.RawMessage(`{"created":"hello"}`), nil
	}
	f := newToolFixture(t, tool)
	grantWriteTool(t, f.dir)
	worker := f.run()
	done := f.startToolCall(context.Background(), worker, `{"text":"hello"}`)
	request := f.pendingApproval(worker, "pending", nil)
	f.call("POST", "/v1/requests/"+request.ID+"/reply", "", map[string]string{"answer": "allow"}, http.StatusOK, "")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("tool did not start")
	}
	replaceFile(t, filepath.Join(f.dir, "tool-grants.json"), `{"projects":[]}`)
	close(release)
	result := receive(t, done)
	if result.code != http.StatusForbidden || calls.Load() != 1 || !strings.Contains(string(result.body), "may already have occurred") {
		t.Fatalf("revoked write result %d %s after %d calls", result.code, result.body, calls.Load())
	}
}
