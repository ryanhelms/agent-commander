package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/service"
	"agentcommander/internal/toolregistry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWithdrawQuestionSubprocess(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_WITHDRAW_CHILD") != "1" {
		t.Skip("withdraw subprocess")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AGENT_COMMANDER_TEST_WITHDRAW_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestWithdrawQuestionCLIAndMCP(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1 for Unix socket and stdio integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-withdraw-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	grant, _ := json.Marshal(map[string]any{"projects": []any{map[string]any{"path": dir, "tools": map[string]int{"acme.test.write": 1}}}})
	if err := os.WriteFile(filepath.Join(dir, "tool-grants.json"), grant, 0600); err != nil {
		t.Fatal(err)
	}
	var writes atomic.Int32
	write := toolregistry.Tool{
		Descriptor: toolregistry.Descriptor{ID: "acme.test.write", Version: 1, Action: toolregistry.Write, Description: "Test approval", InputSchema: json.RawMessage(`{"type":"object"}`)},
		Run: func(context.Context, toolregistry.Scope, map[string]any) (json.RawMessage, error) {
			writes.Add(1)
			return json.RawMessage(`{}`), nil
		},
	}
	launches := make(captureLaunch, 3)
	handler, err := service.New(dir, launches, write)
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	owner := localapi.New(socket, "")
	call := func(client *localapi.Client, method, path string, in, out any) {
		t.Helper()
		raw, err := client.Do(ctx, method, path, in)
		if err != nil {
			t.Fatal(err)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var runInfo service.Run
	call(owner, "POST", "/v1/runs", map[string]string{"path": dir, "task": "review", "client": "claude"}, &runInfo)
	nextLaunch := func() service.LaunchSpec {
		t.Helper()
		select {
		case spec := <-launches:
			return spec
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return service.LaunchSpec{}
		}
	}
	coordinator := nextLaunch()
	coordAPI := localapi.New(socket, coordinator.Token)
	delegate := func(name string) service.LaunchSpec {
		t.Helper()
		call(coordAPI, "POST", "/v1/runs/"+runInfo.ID+"/workers", map[string]string{"name": name, "task": "review " + name}, nil)
		return nextLaunch()
	}
	worker, other := delegate("requester"), delegate("other")
	workerAPI := localapi.New(socket, worker.Token)
	path := "/v1/workers/" + worker.ID
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(workerID, token, request string) ([]byte, error) {
		t.Helper()
		args, _ := json.Marshal([]string{"withdraw-question", request})
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWithdrawQuestionSubprocess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_WITHDRAW_CHILD=1", "AGENT_COMMANDER_TEST_WITHDRAW_ARGS="+string(args),
			"AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+workerID, "AGENT_COMMANDER_TOKEN="+token)
		return cmd.CombinedOutput()
	}
	mcpCmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	mcpCmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket,
		"AGENT_COMMANDER_WORKER_ID="+worker.ID, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+worker.Token, "AGENT_COMMANDER_ROLE=worker")
	client := mcp.NewClient(&mcp.Implementation{Name: "withdraw-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: mcpCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	raw, err := callMCP(ctx, session, "commander_ask", map[string]string{"question": "Original question?"})
	var question service.Question
	if err != nil || json.Unmarshal(raw, &question) != nil || question.ID == "" || question.Status != "pending" {
		t.Fatalf("ask: %s (%v)", raw, err)
	}
	for _, caller := range []struct{ worker, token, code string }{
		{worker.ID, "", "(403)"}, {worker.ID, other.Token, "(403)"}, {other.ID, other.Token, "(404)"},
	} {
		if output, err := command(caller.worker, caller.token, question.ID); err == nil || !strings.Contains(string(output), caller.code) {
			t.Fatalf("foreign caller was not refused: %s (%v)", output, err)
		}
	}
	for range 2 {
		output, err := command(worker.ID, worker.Token, question.ID)
		var got service.Question
		if err != nil || json.Unmarshal(output, &got) != nil || got.ID != question.ID || got.Question != question.Question || got.Status != "cancelled" {
			t.Fatalf("withdrawal did not preserve the cancelled question: %s (%v)", output, err)
		}
	}
	raw, err = callMCP(ctx, session, "commander_wait", map[string]any{"request_id": question.ID, "timeout_seconds": 1})
	var waited service.Question
	if err != nil || json.Unmarshal(raw, &waited) != nil || waited.ID != question.ID || waited.Status != "cancelled" {
		t.Fatalf("MCP did not observe the same cancelled question: %s (%v)", raw, err)
	}
	var answered service.Question
	call(workerAPI, "POST", path+"/questions", map[string]string{"question": "Already answered?"}, &answered)
	call(owner, "POST", "/v1/requests/"+answered.ID+"/reply", map[string]string{"answer": "yes"}, nil)
	if output, err := command(worker.ID, worker.Token, answered.ID); err == nil || !strings.Contains(string(output), "(409)") {
		t.Fatalf("answered question was withdrawn: %s (%v)", output, err)
	}
	call(workerAPI, "POST", path+"/state", map[string]string{"state": "working"}, nil)
	call(owner, "POST", path+"/native-session", service.NativeSession{HarnessInstance: "fixture", SessionID: "permission"}, nil)
	var permission service.Question
	call(workerAPI, "POST", path+"/questions", map[string]any{
		"question": "Allow provider action?", "choices": []service.QuestionChoice{{ID: "allow_once", Label: "Allow once"}},
		"provider_turn": "initial-" + worker.ID, "provider_request": "provider-approval",
	}, &permission)
	if output, err := command(worker.ID, worker.Token, permission.ID); err == nil || !strings.Contains(string(output), "(409)") {
		t.Fatalf("provider permission was withdrawn: %s (%v)", output, err)
	}

	// A real write-tool approval uses the same worker-only withdrawal route,
	// but is not an ordinary question and must remain pending.
	toolDone := make(chan error, 1)
	go func() {
		_, err := coordAPI.Do(ctx, "POST", "/v1/runs/"+runInfo.ID+"/workers/"+coordinator.ID+"/tools/calls", toolregistry.Invocation{ID: "acme.test.write", Version: 1, Arguments: json.RawMessage(`{}`)})
		toolDone <- err
	}()
	var approval service.Question
	for approval.ID == "" {
		var snapshot service.Run
		call(owner, "GET", "/v1/runs/"+runInfo.ID, nil, &snapshot)
		for _, q := range snapshot.Requests {
			if q.Kind == service.ToolApprovalKind && q.Status == "pending" {
				approval = *q
			}
		}
		if approval.ID == "" {
			select {
			case err := <-toolDone:
				t.Fatalf("tool call ended before approval: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	if output, err := command(coordinator.ID, coordinator.Token, approval.ID); err == nil || !strings.Contains(string(output), "(409)") {
		t.Fatalf("tool approval was withdrawn: %s (%v)", output, err)
	}
	call(owner, "POST", "/v1/requests/"+approval.ID+"/reply", map[string]string{"answer": "deny"}, nil)
	if err := <-toolDone; err != nil || writes.Load() != 0 {
		t.Fatalf("denied tool call ran or failed: %v, writes=%d", err, writes.Load())
	}
}
