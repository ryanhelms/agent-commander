package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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

func TestFrontendCallRealService(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires disposable service and stdio")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-front-real-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	starts := make(captureLaunch, 4)
	handler, err := service.New(dir, starts)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go server.Serve(l)
	t.Cleanup(func() { server.Close() })
	owner := localapi.New(socket, "")
	raw, err := owner.Do(ctx, "POST", "/v1/runs", map[string]string{"path": dir, "task": "frontend test", "client": "codex"})
	if err != nil {
		t.Fatal(err)
	}
	var runInfo service.Run
	if err := json.Unmarshal(raw, &runInfo); err != nil {
		t.Fatal(err)
	}
	coordinator := <-starts
	coordAPI := localapi.New(socket, coordinator.Token)
	for _, name := range []string{"worker", "sibling"} {
		if _, err := coordAPI.Do(ctx, "POST", "/v1/runs/"+runInfo.ID+"/workers", map[string]string{"parent_id": coordinator.ID, "name": name, "task": "test"}); err != nil {
			t.Fatal(err)
		}
	}
	worker, sibling := <-starts, <-starts
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(id, token, input string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestFrontendCallCLIChild$")
		cmd.Env = append(os.Environ(), "AC_FRONTEND_CALL_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+id, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+token)
		cmd.Stdin = strings.NewReader(input)
		return cmd.CombinedOutput()
	}
	const input = `{"name":"select_document","arguments":{"document":9007199254740993}}`
	if out, err := command(worker.ID, worker.Token, input); err == nil || !strings.Contains(string(out), "no authorized frontend tool turn") {
		t.Fatalf("inactive round: %s %v", out, err)
	}
	workerAPI := localapi.New(socket, worker.Token)
	workerPath := "/v1/workers/" + worker.ID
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
	body, _ := json.Marshal(map[string]any{"threadId": worker.ID, "runId": "frontend-call", "messages": []any{map[string]string{"role": "user", "content": "select"}}, "forwardedProps": map[string]int{"generation": 2}, "tools": []any{map[string]any{"name": "select_document", "description": "Select", "parameters": map[string]any{"type": "object", "properties": map[string]any{"document": map[string]string{"type": "integer"}}}}}})
	_, err = owner.Do(ctx, "POST", "/v1/ag-ui/workers/"+worker.ID+"/run", json.RawMessage(body))
	if err == nil || !strings.Contains(err.Error(), "worker has no verified frontend tool bridge") {
		t.Fatalf("tool-bearing follow-up without a bridge: %v", err)
	}
	child := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	child.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+worker.ID, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+worker.Token, "AGENT_COMMANDER_ROLE=worker")
	client := mcp.NewClient(&mcp.Implementation{Name: "frontend-call-integration", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: child}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", "http://localhost/v1/ag-ui/workers/"+worker.ID+"/run", bytes.NewReader(body))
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
		b, _ := io.ReadAll(stream.Body)
		t.Fatalf("stream %s %s", stream.Status, b)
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
				t.Fatalf("bad event %s", data)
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
	for _, token := range []string{"", "bad-token", sibling.Token, coordinator.Token} {
		if out, err := command(worker.ID, token, input); err == nil {
			t.Fatalf("foreign call accepted: %s", out)
		}
	}
	if out, err := command(worker.ID, worker.Token, `{"name":"missing","arguments":{}}`); err == nil {
		t.Fatalf("unknown tool accepted: %s", out)
	}
	if out, err := command(worker.ID, worker.Token, `{"name":"select_document","arguments":{"document":"bad"}}`); err == nil {
		t.Fatalf("schema-invalid arguments accepted: %s", out)
	}
	oversize := `{"name":"select_document","arguments":{"text":"` + strings.Repeat("<", 3000) + `"}}`
	if out, err := command(worker.ID, worker.Token, oversize); err == nil || !strings.Contains(string(out), "size limit") {
		t.Fatalf("serialized argument limit: %s %v", out, err)
	}
	type answer struct {
		out []byte
		err error
	}
	completed := make(chan answer, 1)
	go func() { out, err := command(worker.ID, worker.Token, input); completed <- answer{out, err} }()
	arguments := await("TOOL_CALL_ARGS")["delta"].(string)
	if !strings.Contains(arguments, "9007199254740993") {
		t.Fatalf("rounded arguments %s", arguments)
	}
	id := await("TOOL_CALL_END")["toolCallId"].(string)
	resultPath := "/v1/ag-ui/workers/" + worker.ID + "/operations/" + operation + "/tools/" + id + "/result"
	if _, err := owner.Do(ctx, "POST", resultPath, map[string]string{"id": "app-result", "role": "tool", "toolCallId": id, "content": "Selected plan"}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-completed:
		var result struct{ Content, Error string }
		if got.err != nil || json.Unmarshal(got.out, &result) != nil || result.Content != "Selected plan" || result.Error != "" {
			t.Fatalf("CLI result %s %v", got.out, got.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	await("TOOL_CALL_RESULT")
	go func() { out, err := command(worker.ID, worker.Token, input); completed <- answer{out, err} }()
	await("TOOL_CALL_ARGS")
	id = await("TOOL_CALL_END")["toolCallId"].(string)
	resultPath = "/v1/ag-ui/workers/" + worker.ID + "/operations/" + operation + "/tools/" + id + "/result"
	if _, err := owner.Do(ctx, "POST", resultPath, map[string]string{"id": "app-error", "role": "tool", "toolCallId": id, "content": "partial", "error": "denied by app"}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-completed:
		if got.err == nil || !strings.Contains(string(got.out), `"content":"partial"`) || !strings.Contains(string(got.out), `"error":"denied by app"`) {
			t.Fatalf("app error %s %v", got.out, got.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
