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
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFrontendToolsCLIChild(t *testing.T) {
	if os.Getenv("AC_FRONTEND_LIST_CHILD") != "1" {
		t.Skip("subprocess helper")
	}
	if err := run([]string{"frontend-tools"}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestFrontendToolsCLIRealService(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires disposable Unix socket and stdio")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-frontend-int-")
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
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var ready atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/frontend-tools/ready") {
			ready.Add(1)
		}
		handler.ServeHTTP(w, r)
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	owner := localapi.New(socket, "")
	var runInfo service.Run
	create, err := owner.Do(ctx, "POST", "/v1/runs", map[string]string{"task": "frontend discovery", "path": dir, "client": "codex"})
	if err != nil || json.Unmarshal(create, &runInfo) != nil {
		t.Fatalf("create: %s %v", create, err)
	}
	coordinator := <-starts
	coordinatorAPI := localapi.New(socket, coordinator.Token)
	for _, name := range []string{"worker", "sibling"} {
		if _, err := coordinatorAPI.Do(ctx, "POST", "/v1/runs/"+runInfo.ID+"/workers", map[string]string{"parent_id": coordinator.ID, "name": name, "task": "test"}); err != nil {
			t.Fatal(err)
		}
	}
	worker, sibling := <-starts, <-starts
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(workerID, token string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestFrontendToolsCLIChild$")
		cmd.Env = append(os.Environ(), "AC_FRONTEND_LIST_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+workerID, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+token)
		return cmd.CombinedOutput()
	}
	if out, err := command(worker.ID, worker.Token); err != nil || strings.TrimSpace(string(out)) != "[]" || ready.Load() != 0 {
		t.Fatalf("empty listing or unexpected readiness: %s %v ready=%d", out, err, ready.Load())
	}
	for _, token := range []string{"", "bad-token", sibling.Token, coordinator.Token} {
		if out, err := command(worker.ID, token); err == nil {
			t.Fatalf("foreign or owner token accepted: %s", out)
		}
	}
	if ready.Load() != 0 {
		t.Fatal("CLI announced readiness")
	}
	child := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	child.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+worker.ID, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+worker.Token, "AGENT_COMMANDER_ROLE=worker")
	client := mcp.NewClient(&mcp.Implementation{Name: "frontend-list-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: child}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	workerAPI := localapi.New(socket, worker.Token)
	workerPath := "/v1/workers/" + worker.ID
	for _, step := range []struct {
		path string
		body any
	}{
		{"/state", map[string]string{"state": "working"}}, {"/control/ready", struct{}{}}, {"/control/finish", map[string]string{"state": "completed"}},
	} {
		if _, err := workerAPI.Do(ctx, "POST", workerPath+step.path, step.body); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := owner.Do(ctx, "POST", workerPath+"/control", map[string]any{"held": true, "generation": 1}); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"threadId": worker.ID, "runId": "frontend-list", "messages": []any{map[string]string{"role": "user", "content": "select"}}, "forwardedProps": map[string]int{"generation": 2}, "tools": []any{map[string]any{"name": "select_document", "description": "Select", "parameters": map[string]any{"type": "object", "maximum": int64(9007199254740993)}}}})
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
		t.Fatalf("follow-up: %s %s", stream.Status, b)
	}
	scanner := bufio.NewScanner(stream.Body)
	var operation string
	for scanner.Scan() {
		line, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		var event struct {
			Type     string `json:"type"`
			Snapshot struct {
				OperationID string `json:"operationId"`
			} `json:"snapshot"`
		}
		if json.Unmarshal([]byte(line), &event) == nil && event.Type == "STATE_SNAPSHOT" {
			operation = event.Snapshot.OperationID
			break
		}
	}
	if operation == "" {
		t.Fatalf("missing operation: %v", scanner.Err())
	}
	if _, err := workerAPI.Do(ctx, "POST", workerPath+"/messages/"+operation+"/claim", struct{}{}); err != nil {
		t.Fatal(err)
	}
	mcpResult, err := callMCP(ctx, session, "commander_frontend_tools", struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	cliResult, err := command(worker.ID, worker.Token)
	if err != nil {
		t.Fatalf("CLI: %s %v", cliResult, err)
	}
	var a, b bytes.Buffer
	if json.Compact(&a, mcpResult) != nil || json.Compact(&b, cliResult) != nil || a.String() != b.String() || !strings.Contains(a.String(), "9007199254740993") || !strings.Contains(a.String(), "select_document") {
		t.Fatalf("mismatched active listing: MCP %s CLI %s", mcpResult, cliResult)
	}
	if _, err := owner.Do(ctx, "POST", workerPath+"/control", map[string]any{"held": false, "generation": 2}); err != nil {
		t.Fatal(err)
	}
	if out, err := command(worker.ID, worker.Token); err != nil || strings.TrimSpace(string(out)) != "[]" {
		t.Fatalf("ended listing: %s %v", out, err)
	}
}
