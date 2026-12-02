package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	"agentcommander/internal/toolregistry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestListToolsSubprocess(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_LIST_TOOLS_CHILD") != "1" {
		t.Skip("list-tools subprocess")
	}
	if err := run([]string{"list-tools"}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func listToolsCommandProcess(ctx context.Context, t *testing.T, dir, socket, runID, workerID, token string) ([]byte, error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestListToolsSubprocess$")
	cmd.Env = append(os.Environ(), "COMMANDER_TEST_LIST_TOOLS_CHILD=1", "AGENT_COMMANDER_HOME="+dir,
		"AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_RUN_ID="+runID,
		"AGENT_COMMANDER_WORKER_ID="+workerID, "AGENT_COMMANDER_TOKEN="+token, "AGENT_COMMANDER_ROLE=worker")
	return cmd.CombinedOutput()
}

func listToolsMCP(ctx context.Context, t *testing.T, dir, socket, runID, workerID, token string) *mcp.ClientSession {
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
	client := mcp.NewClient(&mcp.Implementation{Name: "list-tools-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func compactJSON(t *testing.T, raw []byte) string {
	t.Helper()
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		t.Fatalf("invalid JSON %q: %v", raw, err)
	}
	return compact.String()
}

// Test the real registered MCP schema and command dispatch even in the default
// suite. The fixture captures the route and does not model authorization.
func TestListToolsRegisteredMCPAndCLI(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-list-tools-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	const payload = `{"tools":[{"id":"fixture.echo","version":1,"action":"read","description":"fixture","input_schema":{"type":"object","properties":{"count":{"type":"integer","maximum":9007199254740993}}}}]}`
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/workers/worker-1/frontend-tools/ready" {
			_, _ = fmt.Fprint(w, `{}`)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/v1/runs/run-1/workers/worker-1/tools" || r.Header.Get("Authorization") != "Bearer worker-token" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = fmt.Fprint(w, payload)
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	cmd, ok := findCommand("list-tools")
	if !ok || cmd.run == nil || cmd.call != nil {
		t.Fatal("list-tools is not registered as a run command")
	}
	if err := cmd.run(ctx, commandEnv{}, []string{"list-tools", "unexpected"}); err == nil {
		t.Fatal("list-tools accepted an extra argument")
	}
	output, err := listToolsCommandProcess(ctx, t, dir, socket, "run-1", "worker-1", "worker-token")
	if err != nil || compactJSON(t, output) != compactJSON(t, []byte(payload)) {
		t.Fatalf("CLI output %s: %v", output, err)
	}
	session := listToolsMCP(ctx, t, dir, socket, "run-1", "worker-1", "worker-token")
	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range listed.Tools {
		if tool.Name != "commander_list_tools" {
			continue
		}
		found = true
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil || compactJSON(t, raw) != `{"additionalProperties":false,"type":"object"}` {
			t.Fatalf("unexpected registered MCP schema %s: %v", raw, err)
		}
	}
	if !found {
		t.Fatal("registered MCP tool missing")
	}
	raw, err := callMCP(ctx, session, "commander_list_tools", struct{}{})
	if err != nil || compactJSON(t, raw) != compactJSON(t, output) {
		t.Fatalf("MCP output %s: %v", raw, err)
	}
	for _, ids := range [][2]string{{"", "worker-1"}, {"../run", "worker-1"}, {"run-1", ""}, {"run-1", "../worker"}} {
		if out, err := listToolsCommandProcess(ctx, t, dir, socket, ids[0], ids[1], "worker-token"); err == nil {
			t.Errorf("accepted invalid managed IDs %q: %s", ids, out)
		}
	}
}

func TestListToolsRealServiceAuthorization(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1 for real service integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-list-service-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	grants, _ := json.Marshal(map[string]any{"projects": []any{map[string]any{"path": dir, "tools": map[string]int{"fixture.echo": 1}}}})
	if err := os.WriteFile(filepath.Join(dir, "tool-grants.json"), grants, 0600); err != nil {
		t.Fatal(err)
	}
	tool := toolregistry.Tool{Descriptor: toolregistry.Descriptor{ID: "fixture.echo", Version: 1, Action: toolregistry.Read,
		Description: "fixture", InputSchema: json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer","maximum":9007199254740993}}}`)},
		Run: func(context.Context, toolregistry.Scope, map[string]any) (json.RawMessage, error) {
			return json.RawMessage(`{}`), nil
		}}
	launches := make(captureLaunch, 5)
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
	createRun := func(path string) (service.Run, service.LaunchSpec) {
		t.Helper()
		raw, err := owner.Do(ctx, http.MethodPost, "/v1/runs", map[string]string{"path": path, "task": "discover tools"})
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
	run, coordinator := createRun(dir)
	_, err = localapi.New(socket, coordinator.Token).Do(ctx, http.MethodPost, "/v1/runs/"+run.ID+"/workers", map[string]string{"name": "worker", "task": "read"})
	if err != nil {
		t.Fatal(err)
	}
	worker := <-launches
	otherRun, other := createRun(dir)
	for _, tc := range []struct{ name, run, worker, token, status string }{
		{"owner", run.ID, coordinator.ID, "", "(403)"},
		{"invalid", run.ID, coordinator.ID, "invalid", "(401)"},
		{"foreign", run.ID, coordinator.ID, other.Token, "(403)"},
		{"wrong run", otherRun.ID, coordinator.ID, coordinator.Token, "(403)"},
		{"worker", run.ID, worker.ID, worker.Token, "(403)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if out, err := listToolsCommandProcess(ctx, t, dir, socket, tc.run, tc.worker, tc.token); err == nil || !strings.Contains(string(out), tc.status) {
				t.Fatalf("expected denial %s: %s (%v)", tc.status, out, err)
			}
		})
	}
	output, err := listToolsCommandProcess(ctx, t, dir, socket, run.ID, coordinator.ID, coordinator.Token)
	if err != nil || !strings.Contains(string(output), "9007199254740993") {
		t.Fatalf("coordinator discovery: %s (%v)", output, err)
	}
	session := listToolsMCP(ctx, t, dir, socket, run.ID, coordinator.ID, coordinator.Token)
	raw, err := callMCP(ctx, session, "commander_list_tools", struct{}{})
	if err != nil || compactJSON(t, raw) != compactJSON(t, output) {
		t.Fatalf("MCP/CLI discovery differs: %s / %s (%v)", raw, output, err)
	}
	otherDir := filepath.Join(dir, "other-project")
	if err := os.Mkdir(otherDir, 0700); err != nil {
		t.Fatal(err)
	}
	otherProject, otherCoordinator := createRun(otherDir)
	otherList, err := listToolsCommandProcess(ctx, t, dir, socket, otherProject.ID, otherCoordinator.ID, otherCoordinator.Token)
	if err != nil || compactJSON(t, otherList) != `{"tools":[]}` {
		t.Fatalf("ungranted project listing: %s (%v)", otherList, err)
	}
	// A coordinator started after a grant is revoked does not discover the tool.
	if err := os.WriteFile(filepath.Join(dir, "tool-grants.json"), []byte(`{"projects":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	newRun, newCoordinator := createRun(dir) // run creation refreshes bindings
	newList, err := listToolsCommandProcess(ctx, t, dir, socket, newRun.ID, newCoordinator.ID, newCoordinator.Token)
	if err != nil || compactJSON(t, newList) != `{"tools":[]}` {
		t.Fatalf("new coordinator received revoked grant: %s (%v)", newList, err)
	}
}
