package main

import (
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
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/service"
	"agentcommander/internal/toolregistry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCallToolSubprocess(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_CALL_TOOL_CHILD") != "1" {
		t.Skip("call-tool subprocess")
	}
	if err := run([]string{"call-tool"}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func callToolProcess(ctx context.Context, t *testing.T, dir, socket, runID, workerID, token, input string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestCallToolSubprocess$")
	cmd.Env = append(os.Environ(), "COMMANDER_TEST_CALL_TOOL_CHILD=1", "AGENT_COMMANDER_HOME="+dir,
		"AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_RUN_ID="+runID,
		"AGENT_COMMANDER_WORKER_ID="+workerID, "AGENT_COMMANDER_TOKEN="+token, "AGENT_COMMANDER_ROLE=worker")
	cmd.Stdin = strings.NewReader(input)
	return cmd
}

func callToolSession(ctx context.Context, t *testing.T, dir, socket, runID, workerID, token string) *mcp.ClientSession {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir,
		"AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_RUN_ID="+runID,
		"AGENT_COMMANDER_WORKER_ID="+workerID, "AGENT_COMMANDER_TOKEN="+token,
		"AGENT_COMMANDER_ROLE=coordinator", "COMMANDER_NETWORK_SOCKET="+os.DevNull)
	client := mcp.NewClient(&mcp.Implementation{Name: "call-tool-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func compactToolJSON(t *testing.T, raw []byte) string {
	t.Helper()
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		t.Fatalf("invalid JSON %q: %v", raw, err)
	}
	return compact.String()
}

// Compare the live managed MCP registration and both actual dispatch paths.
func TestCallToolRegisteredMCPAndCLI(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-call-tool-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan []byte, 3)
	const result = `{"number":9007199254740993,"text":"こんにちは"}`
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/workers/worker-1/frontend-tools/ready" {
			_, _ = fmt.Fprint(w, `{}`)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/runs/run-1/workers/worker-1/tools/calls" || r.Header.Get("Authorization") != "Bearer worker-token" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		requests <- body
		_, _ = fmt.Fprint(w, result)
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	registered, ok := findCommand("call-tool")
	if !ok || registered.run == nil || registered.call != nil {
		t.Fatal("call-tool command is not registered")
	}
	if err := registered.run(ctx, commandEnv{}, []string{"call-tool", "extra"}); err == nil {
		t.Fatal("accepted an unexpected command argument")
	}
	session := callToolSession(ctx, t, dir, socket, "run-1", "worker-1", "worker-token")
	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Type                 string   `json:"type"`
		AdditionalProperties bool     `json:"additionalProperties"`
		Required             []string `json:"required"`
		Properties           map[string]struct {
			Type    string `json:"type"`
			Minimum *int   `json:"minimum"`
		} `json:"properties"`
	}
	found := false
	for _, tool := range listed.Tools {
		if tool.Name == "commander_call_tool" {
			data, err := json.Marshal(tool.InputSchema)
			if err != nil || json.Unmarshal(data, &schema) != nil {
				t.Fatalf("invalid MCP schema: %s (%v)", data, err)
			}
			found = true
		}
	}
	if !found || schema.Type != "object" || schema.AdditionalProperties || len(schema.Properties) != 3 ||
		!slices.Equal(schema.Required, []string{"id", "version", "arguments"}) ||
		schema.Properties["id"].Type != "string" || schema.Properties["version"].Type != "integer" ||
		schema.Properties["version"].Minimum == nil || *schema.Properties["version"].Minimum != 1 || schema.Properties["arguments"].Type != "object" {
		t.Fatalf("unexpected MCP schema: %+v", schema)
	}
	const invocation = `{"id":"fixture.echo","version":1,"arguments":{"n":9007199254740993,"text":"$HOME\nこんにちは"}}`
	cli, err := callToolProcess(ctx, t, dir, socket, "run-1", "worker-1", "worker-token", invocation).CombinedOutput()
	if err != nil || compactToolJSON(t, cli) != result {
		t.Fatalf("CLI result %s: %v", cli, err)
	}
	cliRequest := <-requests
	mcpResult, err := callMCP(ctx, session, "commander_call_tool", json.RawMessage(invocation))
	if err != nil || compactToolJSON(t, mcpResult) != compactToolJSON(t, cli) {
		t.Fatalf("MCP result %s: %v", mcpResult, err)
	}
	mcpRequest := <-requests
	if compactToolJSON(t, cliRequest) != compactToolJSON(t, []byte(invocation)) || compactToolJSON(t, mcpRequest) != compactToolJSON(t, cliRequest) {
		t.Fatalf("forwarded requests differ: %s / %s", cliRequest, mcpRequest)
	}
	file, err := os.CreateTemp(dir, "invocation-")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(invocation); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	fileCommand := callToolProcess(ctx, t, dir, socket, "run-1", "worker-1", "worker-token", "")
	fileCommand.Stdin = file
	fileResult, err := fileCommand.CombinedOutput()
	if err != nil || compactToolJSON(t, fileResult) != result {
		t.Fatalf("regular-file stdin result %s: %v", fileResult, err)
	}
	if fileRequest := <-requests; compactToolJSON(t, fileRequest) != compactToolJSON(t, cliRequest) {
		t.Fatalf("regular-file stdin changed the invocation: %s", fileRequest)
	}
	if output, err := callToolProcess(ctx, t, dir, socket, "run-1", "worker-1", "worker-token", "").CombinedOutput(); err == nil {
		t.Fatalf("empty pipe was accepted: %s", output)
	}
	for _, input := range []string{"", `{} {}`, `{`, strings.Repeat(" ", scopedToolStdinLimit+1)} {
		var output bytes.Buffer
		if err := callTool(ctx, localapi.New(socket, "worker-token"), "run-1", "worker-1", strings.NewReader(input), &output); err == nil {
			t.Fatalf("accepted invalid or oversized stdin")
		}
	}
	for _, ids := range [][2]string{{"", "worker-1"}, {"../run", "worker-1"}, {"run-1", ""}, {"run-1", "../worker"}} {
		if err := callTool(ctx, localapi.New(socket, "worker-token"), ids[0], ids[1], strings.NewReader(invocation), io.Discard); err == nil {
			t.Errorf("accepted invalid managed IDs %q", ids)
		}
	}
}

func TestCallToolRealServiceApprovalAndAuthorization(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1 for real service integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-call-service-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	grants, _ := json.Marshal(map[string]any{"projects": []any{map[string]any{"path": dir, "tools": map[string]int{"fixture.write": 1}}}})
	if err := os.WriteFile(filepath.Join(dir, "tool-grants.json"), grants, 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	tool := toolregistry.Tool{Descriptor: toolregistry.Descriptor{ID: "fixture.write", Version: 1, Action: toolregistry.Write,
		Description: "Write a fixture", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["n"],"properties":{"n":{"type":"integer"}}}`)},
		Run: func(_ context.Context, _ toolregistry.Scope, args map[string]any) (json.RawMessage, error) {
			calls.Add(1)
			return json.Marshal(map[string]any{"n": args["n"]})
		}}
	launches := make(captureLaunch, 3)
	handler, err := service.New(dir, launches, tool)
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	owner := localapi.New(socket, "")
	createRun := func() (service.Run, service.LaunchSpec) {
		t.Helper()
		raw, err := owner.Do(ctx, http.MethodPost, "/v1/runs", map[string]string{"path": dir, "task": "exercise scoped tools"})
		var run service.Run
		if err != nil || json.Unmarshal(raw, &run) != nil {
			t.Fatalf("create run: %s (%v)", raw, err)
		}
		select {
		case spec := <-launches:
			return run, spec
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return service.Run{}, service.LaunchSpec{}
		}
	}
	runInfo, coordinator := createRun()
	_, err = localapi.New(socket, coordinator.Token).Do(ctx, http.MethodPost, "/v1/runs/"+runInfo.ID+"/workers", map[string]string{"name": "worker", "task": "read"})
	if err != nil {
		t.Fatal(err)
	}
	worker := <-launches
	otherRun, other := createRun()
	const invocation = `{"id":"fixture.write","version":1,"arguments":{"n":9007199254740993}}`
	for _, tc := range []struct{ name, run, worker, token, status string }{
		{"owner", runInfo.ID, coordinator.ID, "", "(403)"},
		{"invalid", runInfo.ID, coordinator.ID, "invalid", "(401)"},
		{"foreign", runInfo.ID, coordinator.ID, other.Token, "(403)"},
		{"wrong run", otherRun.ID, coordinator.ID, coordinator.Token, "(403)"},
		{"worker", runInfo.ID, worker.ID, worker.Token, "(403)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := callToolProcess(ctx, t, dir, socket, tc.run, tc.worker, tc.token, invocation).CombinedOutput()
			if err == nil || !strings.Contains(string(out), tc.status) {
				t.Fatalf("expected denial %s: %s (%v)", tc.status, out, err)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatal("denied invocation ran the tool")
	}
	for _, invalid := range []struct{ input, status string }{
		{`{"id":"fixture.write","version":2,"arguments":{"n":1}}`, "(403)"},
		{`{"id":"fixture.write","version":0,"arguments":{"n":1}}`, "(400)"},
		{`{"id":"fixture.write","version":1,"arguments":{"n":"wrong"}}`, "(400)"},
		{`{"id":"fixture.write","version":1,"arguments":{"n":1},"extra":true}`, "(400)"},
		{`{"id":"fixture.write","version":1,"arguments":{"n":1,"padding":"` + strings.Repeat("x", 17<<10) + `"}}`, "(400)"},
		// json.Marshal escapes '<' while forwarding RawMessage, so this input
		// crosses the service limit even though its original bytes do not.
		{`{"id":"fixture.write","version":1,"arguments":{"n":1,"padding":"` + strings.Repeat("<", 3000) + `"}}`, "(400)"},
	} {
		out, err := callToolProcess(ctx, t, dir, socket, runInfo.ID, coordinator.ID, coordinator.Token, invalid.input).CombinedOutput()
		if err == nil || !strings.Contains(string(out), invalid.status) {
			t.Fatalf("expected invalid invocation %s: %s (%v)", invalid.status, out, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid invocation ran the tool")
	}
	seen := map[string]bool{}
	pending := func() service.Question {
		t.Helper()
		for {
			raw, err := owner.Do(ctx, http.MethodGet, "/v1/runs/"+runInfo.ID, nil)
			var run service.Run
			if err != nil || json.Unmarshal(raw, &run) != nil {
				t.Fatalf("read pending approval: %s (%v)", raw, err)
			}
			for _, question := range run.Requests {
				if question.Kind == service.ToolApprovalKind && question.Status == "pending" && !seen[question.ID] {
					seen[question.ID] = true
					return *question
				}
			}
			select {
			case <-ctx.Done():
				t.Fatal("timed out waiting for approval")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	answer := func(id, choice string) {
		t.Helper()
		if _, err := owner.Do(ctx, http.MethodPost, "/v1/requests/"+id+"/reply", map[string]string{"answer": choice}); err != nil {
			t.Fatal(err)
		}
	}
	start := func() (*bytes.Buffer, <-chan error) {
		t.Helper()
		command := callToolProcess(ctx, t, dir, socket, runInfo.ID, coordinator.ID, coordinator.Token, invocation)
		var output bytes.Buffer
		command.Stdout, command.Stderr = &output, &output
		done := make(chan error, 1)
		go func() { done <- command.Run() }()
		return &output, done
	}
	output, done := start()
	question := pending()
	if question.ToolCall == nil || question.ToolCall.Tool != "fixture.write" || !strings.Contains(string(question.ToolCall.Arguments), "9007199254740993") {
		t.Fatalf("wrong approval: %+v", question)
	}
	// The ordinary client times out after 15 seconds; the approval-aware
	// transport must remain open until the owner answers.
	select {
	case err := <-done:
		t.Fatalf("call ended before approval: %v", err)
	case <-time.After(16 * time.Second):
	}
	if calls.Load() != 0 {
		t.Fatal("write ran before approval")
	}
	answer(question.ID, "allow")
	if err := <-done; err != nil || compactToolJSON(t, output.Bytes()) != `{"n":9007199254740993}` || calls.Load() != 1 {
		t.Fatalf("approved result %s (%v), calls %d", output.String(), err, calls.Load())
	}
	output, done = start()
	question = pending()
	answer(question.ID, "deny")
	if err := <-done; err != nil || !strings.Contains(output.String(), `"by": "person"`) || calls.Load() != 1 {
		t.Fatalf("refused result %s (%v), calls %d", output.String(), err, calls.Load())
	}
	callCtx, callCancel := context.WithCancel(ctx)
	cancelled := make(chan error, 1)
	go func() {
		cancelled <- callTool(callCtx, localapi.New(socket, coordinator.Token), runInfo.ID, coordinator.ID, strings.NewReader(invocation), io.Discard)
	}()
	question = pending()
	callCancel()
	if err := <-cancelled; err == nil || calls.Load() != 1 {
		t.Fatalf("cancelled pending call: %v, calls %d", err, calls.Load())
	}
	for {
		raw, err := owner.Do(ctx, http.MethodGet, "/v1/runs/"+runInfo.ID, nil)
		var current service.Run
		if err != nil || json.Unmarshal(raw, &current) != nil {
			t.Fatalf("read cancelled approval: %s (%v)", raw, err)
		}
		settled := false
		for _, item := range current.Requests {
			if item.ID == question.ID && item.Status == "cancelled" {
				settled = true
			}
		}
		if settled {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("cancelled approval did not settle")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestCallToolDoesNotRetryAfterConnectionLoss(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-call-drop-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	err = callTool(ctx, localapi.New(socket, "worker-token"), "run-1", "worker-1", strings.NewReader(`{"id":"fixture.write","version":1,"arguments":{}}`), io.Discard)
	if err == nil || attempts.Load() != 1 {
		t.Fatalf("connection failure: %v, attempts %d", err, attempts.Load())
	}
}

func TestCallToolSignalCancelsOpenStdin(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-call-signal-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) })}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	for _, tc := range []struct {
		name   string
		signal os.Signal
	}{{"interrupt", os.Interrupt}, {"terminate", syscall.SIGTERM}} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := callToolProcess(ctx, t, dir, socket, "run-1", "worker-1", "worker-token", "")
			cmd.Stdin = nil
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer stdin.Close()
			var output bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &output
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(stdin, `{`); err != nil {
				t.Fatal(err)
			}
			// Leave the pipe open after an incomplete JSON value so the CLI is
			// blocked reading it when the signal arrives.
			time.Sleep(200 * time.Millisecond)
			if err := cmd.Process.Signal(tc.signal); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				if err == nil || !strings.Contains(output.String(), "context canceled") {
					t.Fatalf("signal did not cancel the stdin read: %s (%v)", output.String(), err)
				}
			case <-time.After(2 * time.Second):
				_ = cmd.Process.Kill()
				<-done
				t.Fatal("call-tool remained blocked on open stdin after signal")
			}
		})
	}
	if requests.Load() != 0 {
		t.Fatalf("cancelled input dispatched %d requests", requests.Load())
	}
}

func TestCancellableStdinReportsClosedFile(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "closed-")
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := (cancellableStdin{ctx: t.Context(), file: file}).Read(make([]byte, 1)); err == nil {
		t.Fatal("closed stdin read succeeded")
	}
}
