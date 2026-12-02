package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFrontendArgumentCLIChild(t *testing.T) {
	if os.Getenv("AC_FRONTEND_ARGUMENT_CHILD") != "1" {
		t.Skip("CLI subprocess")
	}
	if err := run([]string{"api", "POST", os.Getenv("AC_FRONTEND_ARGUMENT_PATH")}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestFrontendArgumentsRealServiceMCPAndCLI(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires disposable service and stdio")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-front-args-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	starts := make(captureLaunch, 3)
	handler, err := service.New(dir, starts)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	owner := localapi.New(socket, "")
	raw, err := owner.Do(ctx, "POST", "/v1/runs", map[string]string{"path": dir, "task": "frontend argument test", "client": "codex"})
	if err != nil {
		t.Fatal(err)
	}
	var runInfo service.Run
	if err := json.Unmarshal(raw, &runInfo); err != nil {
		t.Fatal(err)
	}
	next := func() service.LaunchSpec {
		t.Helper()
		select {
		case spec := <-starts:
			return spec
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return service.LaunchSpec{}
		}
	}
	coord := next()
	coordAPI := localapi.New(socket, coord.Token)
	if _, err := coordAPI.Do(ctx, "POST", "/v1/runs/"+runInfo.ID+"/workers", map[string]string{"parent_id": coord.ID, "name": "worker", "task": "test"}); err != nil {
		t.Fatal(err)
	}
	worker := next()
	workerAPI := localapi.New(socket, worker.Token)
	workerPath := "/v1/workers/" + worker.ID
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	child.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+worker.ID, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+worker.Token, "AGENT_COMMANDER_ROLE=worker")
	client := mcp.NewClient(&mcp.Implementation{Name: "frontend-argument-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: child}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for _, step := range []struct {
		path string
		body any
	}{{"/state", map[string]string{"state": "working"}}, {"/control/ready", struct{}{}}, {"/control/finish", map[string]string{"state": "completed"}}} {
		if _, err := workerAPI.Do(ctx, "POST", workerPath+step.path, step.body); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := owner.Do(ctx, "POST", workerPath+"/control", map[string]any{"held": true, "generation": 1}); err != nil {
		t.Fatal(err)
	}
	followup, _ := json.Marshal(map[string]any{"threadId": worker.ID, "runId": "argument-test", "messages": []any{map[string]string{"role": "user", "content": "select"}}, "forwardedProps": map[string]int{"generation": 2}, "tools": []any{map[string]any{"name": "select_document", "description": "Select", "parameters": map[string]any{"type": "object", "properties": map[string]any{"document": map[string]string{"type": "integer"}}, "required": []string{"document"}}}}})
	req, err := http.NewRequestWithContext(ctx, "POST", "http://localhost/v1/ag-ui/workers/"+worker.ID+"/run", bytes.NewReader(followup))
	if err != nil {
		t.Fatal(err)
	}
	httpClient := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
	stream, err := httpClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if stream.StatusCode != 200 {
		body, _ := io.ReadAll(stream.Body)
		t.Fatalf("follow-up: %s %s", stream.Status, body)
	}
	scanner := bufio.NewScanner(stream.Body)
	await := func(kind string) map[string]any {
		t.Helper()
		for scanner.Scan() {
			data, ok := strings.CutPrefix(scanner.Text(), "data: ")
			if !ok {
				continue
			}
			var event map[string]any
			if json.Unmarshal([]byte(data), &event) != nil {
				t.Fatalf("invalid event %s", data)
			}
			if event["type"] == kind {
				return event
			}
		}
		t.Fatalf("missing %s: %v", kind, scanner.Err())
		return nil
	}
	operation := await("STATE_SNAPSHOT")["snapshot"].(map[string]any)["operationId"].(string)
	if _, err := workerAPI.Do(ctx, "POST", workerPath+"/messages/"+operation+"/claim", struct{}{}); err != nil {
		t.Fatal(err)
	}
	cli := func(input string) ([]byte, error) {
		t.Helper()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestFrontendArgumentCLIChild$")
		cmd.Env = append(os.Environ(), "AC_FRONTEND_ARGUMENT_CHILD=1", "AC_FRONTEND_ARGUMENT_PATH="+workerPath+"/frontend-tools/calls", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_TOKEN="+worker.Token)
		cmd.Stdin = strings.NewReader(input)
		return cmd.CombinedOutput()
	}
	invalid := []string{
		`{"document":9007199254740993,"nested":{"key":"first","key":"second"}}`,
		`{"document":9007199254740993,"nested":{"key":"first","\u006bey":"second"}}`,
		`{"document":9007199254740993,"nested":[{"inner":{"item":1,"item":2}}]}`,
		`{"document":9007199254740993,"nested":{"Key":1,"key":2}}`,
		`{"document":9007199254740993,"nested":{"K":1,"\u212a":2}}`,
		`{"document":9007199254740993,"nested":"\ud800"}`,
		`{"document":9007199254740993,"nested":0.` + strings.Repeat("1", 130) + `}`,
	}
	for _, arguments := range invalid {
		invocation := `{"name":"select_document","arguments":` + arguments + `}`
		if out, err := cli(invocation); err == nil || !strings.Contains(string(out), "unambiguous JSON") {
			t.Fatalf("CLI accepted ambiguous input %s: %s (%v)", arguments, out, err)
		}
		if out, err := callMCP(ctx, session, "commander_call_frontend", json.RawMessage(invocation)); err == nil || !strings.Contains(err.Error(), "unambiguous JSON") {
			t.Fatalf("MCP accepted ambiguous input %s: %s (%v)", arguments, out, err)
		}
	}
	// The service must reject malformed UTF-8 itself, even for callers that
	// do not use either adapter's JSON handling.
	invalidUTF8 := append([]byte(`{"name":"select_document","arguments":{"document":9007199254740993,"text":"`), 0xff)
	invalidUTF8 = append(invalidUTF8, []byte(`"}}`)...)
	req, err = http.NewRequestWithContext(ctx, "POST", "http://localhost"+workerPath+"/frontend-tools/calls", bytes.NewReader(invalidUTF8))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+worker.Token)
	badResponse, err := httpClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	badBody, err := io.ReadAll(badResponse.Body)
	badResponse.Body.Close()
	if err != nil || badResponse.StatusCode != http.StatusBadRequest || !bytes.Contains(badBody, []byte("unambiguous JSON")) {
		t.Fatalf("invalid UTF-8 response: %s %s (%v)", badResponse.Status, badBody, err)
	}
	// A valid CLI invocation must be the first event: rejected invocations
	// must neither reserve nor dispatch an app call.
	cliResult, err := cli(`{"name":"select_document","arguments":{"document":9007199254740993,"text":"cli"}}`)
	var cliCall struct {
		ID string `json:"id"`
	}
	if err != nil || json.Unmarshal(cliResult, &cliCall) != nil || cliCall.ID == "" {
		t.Fatalf("valid CLI call: %s (%v)", cliResult, err)
	}
	if start := await("TOOL_CALL_START"); start["toolCallId"] != cliCall.ID {
		t.Fatalf("rejected call dispatched: %v", start)
	}
	cliArguments := await("TOOL_CALL_ARGS")["delta"].(string)
	if !strings.Contains(cliArguments, "9007199254740993") || !strings.Contains(cliArguments, `"text":"cli"`) {
		t.Fatalf("CLI arguments changed: %s", cliArguments)
	}
	if end := await("TOOL_CALL_END"); end["toolCallId"] != cliCall.ID {
		t.Fatalf("wrong CLI call: %v", end)
	}
	resultPath := "/v1/ag-ui/workers/" + worker.ID + "/operations/" + operation + "/tools/" + cliCall.ID + "/result"
	if _, err := owner.Do(ctx, "POST", resultPath, map[string]string{"id": "app-result-cli", "role": "tool", "toolCallId": cliCall.ID, "content": "selected from CLI"}); err != nil {
		t.Fatal(err)
	}
	await("TOOL_CALL_RESULT")
	// A direct service request preserves literal whitespace and escape lexemes,
	// and avoids attributing either adapter's JSON serialization to the service.
	validArguments := `{ "document" : 9007199254740993, "text":"\u0041", "nested":{"x":2} }`
	invocation := `{"name":"select_document","arguments":` + validArguments + `}`
	req, err = http.NewRequestWithContext(ctx, "POST", "http://localhost"+workerPath+"/frontend-tools/calls", strings.NewReader(invocation))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+worker.Token)
	response, err := httpClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	var accepted struct {
		ID string `json:"id"`
	}
	if response.StatusCode != 200 || json.Unmarshal(body, &accepted) != nil || accepted.ID == "" {
		t.Fatalf("valid direct call: %s %s", response.Status, body)
	}
	start := await("TOOL_CALL_START")
	if start["toolCallId"] != accepted.ID {
		t.Fatalf("rejected call dispatched: %v", start)
	}
	args := await("TOOL_CALL_ARGS")["delta"].(string)
	if args != validArguments {
		t.Fatalf("service changed valid argument bytes: %q != %q", args, validArguments)
	}
	if end := await("TOOL_CALL_END"); end["toolCallId"] != accepted.ID {
		t.Fatalf("wrong accepted call: %v", end)
	}
	resultPath = "/v1/ag-ui/workers/" + worker.ID + "/operations/" + operation + "/tools/" + accepted.ID + "/result"
	if _, err := owner.Do(ctx, "POST", resultPath, map[string]string{"id": "app-result", "role": "tool", "toolCallId": accepted.ID, "content": "selected"}); err != nil {
		t.Fatal(err)
	}
	await("TOOL_CALL_RESULT")
	// Verify an accepted large integer also passes through the actual MCP bridge.
	answers := make(chan error, 1)
	go func() {
		result, err := callMCP(ctx, session, "commander_call_frontend", json.RawMessage(`{"name":"select_document","arguments":{"document":9007199254740993}}`))
		if err == nil && string(result) != "selected again" {
			err = fmt.Errorf("unexpected MCP result %s", result)
		}
		answers <- err
	}()
	await("TOOL_CALL_START")
	args = await("TOOL_CALL_ARGS")["delta"].(string)
	if !strings.Contains(args, "9007199254740993") {
		t.Fatalf("MCP rounded large integer: %s", args)
	}
	end := await("TOOL_CALL_END")
	id := end["toolCallId"].(string)
	resultPath = "/v1/ag-ui/workers/" + worker.ID + "/operations/" + operation + "/tools/" + id + "/result"
	if _, err := owner.Do(ctx, "POST", resultPath, map[string]string{"id": "app-result-2", "role": "tool", "toolCallId": id, "content": "selected again"}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-answers:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
