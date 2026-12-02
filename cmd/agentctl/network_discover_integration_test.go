package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNetworkDiscoverSubprocess(t *testing.T) {
	if os.Getenv("AC_TEST_NETWORK_DISCOVER_CHILD") != "1" {
		t.Skip("discovery subprocess")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AC_TEST_NETWORK_DISCOVER_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestNetworkDiscoverCLIAndMCP(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires disposable Unix socket and stdio")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-net-discover-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	starts := make(captureLaunch, 4)
	api, err := service.New(dir, starts)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, token string, in any) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(in)
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	if w := request("POST", "/v1/runs", "", map[string]string{"path": dir, "task": "discovery", "client": "codex"}); w.Code != 201 {
		t.Fatalf("create run: %s", w.Body.String())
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
	coordinator := next()
	if w := request("POST", "/v1/runs/"+coordinator.RunID+"/workers", coordinator.Token, map[string]string{"name": "child", "task": "review"}); w.Code != 201 {
		t.Fatalf("delegate: %s", w.Body.String())
	}
	child := next()
	base := filepath.Join(dir, ".agent-commander")
	if err := os.Mkdir(base, 0700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(base, "network.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var calls, admitted, mode atomic.Int32
	const valid = `{"ok":true,"data":{"resources":[{"id":"shared","actions":["agent.ask"]}],"actionContracts":{"agent.ask":{"schema":"example"}}}}`
	device := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/coordinator/discover" {
			http.Error(w, "unexpected operation", 404)
			return
		}
		proof := httptest.NewRequest("GET", "/v1/network/coordinator", nil)
		for _, h := range []string{"Authorization", "X-Commander-Run", "X-Commander-Worker"} {
			proof.Header[h] = r.Header.Values(h)
		}
		attest := httptest.NewRecorder()
		api.ServeHTTP(attest, proof)
		if attest.Code != 200 {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"error":"invalid caller"}`))
			return
		}
		data, err := io.ReadAll(r.Body)
		if err != nil || string(data) != "{}" {
			http.Error(w, "unexpected body", 400)
			return
		}
		admitted.Add(1)
		switch mode.Load() {
		case 1:
			_, _ = w.Write([]byte("invalid json"))
		case 2:
			_, _ = w.Write([]byte(strings.Repeat(" ", (4<<20)+1)))
		default:
			_, _ = w.Write([]byte(valid))
		}
	})}
	go device.Serve(listener)
	t.Cleanup(func() { device.Close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(role, runID, actor, token, override string, args ...string) ([]byte, error) {
		t.Helper()
		encoded, _ := json.Marshal(args)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestNetworkDiscoverSubprocess$")
		cmd.Env = append(os.Environ(), "AC_TEST_NETWORK_DISCOVER_CHILD=1", "AC_TEST_NETWORK_DISCOVER_ARGS="+string(encoded), "AGENT_COMMANDER_HOME="+dir, "COMMANDER_NETWORK_SOCKET="+override,
			"AGENT_COMMANDER_ROLE="+role, "AGENT_COMMANDER_RUN_ID="+runID, "AGENT_COMMANDER_WORKER_ID="+actor, "AGENT_COMMANDER_TOKEN="+token)
		return cmd.CombinedOutput()
	}
	cli, err := command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, socket, "network-discover")
	if err != nil || string(cli) != valid {
		t.Fatalf("CLI discovery: %s (%v)", cli, err)
	}
	// Empty override selects the identical home-based socket used by MCP.
	fallback, err := command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, "", "network-discover")
	if err != nil || string(fallback) != valid {
		t.Fatalf("fallback discovery: %s (%v)", fallback, err)
	}
	mcpCmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	mcpCmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "COMMANDER_NETWORK_SOCKET=", "AGENT_COMMANDER_WORKER_ID="+coordinator.ID, "AGENT_COMMANDER_RUN_ID="+coordinator.RunID, "AGENT_COMMANDER_TOKEN="+coordinator.Token, "AGENT_COMMANDER_ROLE=coordinator")
	client := mcp.NewClient(&mcp.Implementation{Name: "network-discover-integration", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: mcpCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	mcpResult, err := callMCP(ctx, session, "commander_network_discover", struct{}{})
	if err != nil || string(mcpResult) != valid || !bytes.Equal(mcpResult, cli) {
		t.Fatalf("MCP discovery: %s (%v)", mcpResult, err)
	}
	for _, tc := range []struct{ role, run, actor, token, want string }{
		{"worker", coordinator.RunID, coordinator.ID, coordinator.Token, "coordinator"},
		{"coordinator", coordinator.RunID, coordinator.ID, "", "scoped credential"},
		{"coordinator", coordinator.RunID, "../other", coordinator.Token, "identity"},
		{"coordinator", "../other", coordinator.ID, coordinator.Token, "run identity"},
		{"coordinator", coordinator.RunID, coordinator.ID, "invalid", "(403)"},
		{"coordinator", coordinator.RunID, coordinator.ID, child.Token, "(403)"},
		{"coordinator", coordinator.RunID, child.ID, child.Token, "(403)"},
		{"coordinator", "other-run", coordinator.ID, coordinator.Token, "(403)"},
	} {
		out, err := command(tc.role, tc.run, tc.actor, tc.token, socket, "network-discover")
		if err == nil || !strings.Contains(string(out), tc.want) {
			t.Fatalf("expected denial %q: %s (%v)", tc.want, out, err)
		}
	}
	before := calls.Load()
	if out, err := command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, socket, "network-discover", "extra"); err == nil || !strings.Contains(string(out), "usage:") {
		t.Fatalf("extra args accepted: %s (%v)", out, err)
	}
	if calls.Load() != before {
		t.Fatal("invalid arguments reached device")
	}
	out, err := command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, filepath.Join(dir, "missing.sock"), "network-discover")
	if err == nil || calls.Load() != before {
		t.Fatalf("missing explicit socket fell back to another socket: %s (%v)", out, err)
	}
	for _, tc := range []struct {
		mode int32
		want string
	}{{1, "invalid JSON response"}, {2, "exceeds 4 MiB"}} {
		mode.Store(tc.mode)
		out, err := command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, socket, "network-discover")
		if err == nil || !strings.Contains(string(out), tc.want) {
			t.Fatalf("expected %s: %s (%v)", tc.want, out, err)
		}
		if result, err := callMCP(ctx, session, "commander_network_discover", struct{}{}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("MCP expected %s: %s (%v)", tc.want, result, err)
		}
	}
	mode.Store(0)
	if w := request("POST", "/v1/workers/"+coordinator.ID+"/state", coordinator.Token, map[string]string{"state": "completed"}); w.Code != 200 {
		t.Fatalf("end coordinator: %s", w.Body.String())
	}
	before = admitted.Load()
	out, err = command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, socket, "network-discover")
	if err == nil || !strings.Contains(string(out), "(403)") || admitted.Load() != before {
		t.Fatalf("ended coordinator discovery: %s (%v)", out, err)
	}
	if result, err := callMCP(ctx, session, "commander_network_discover", struct{}{}); err == nil {
		t.Fatalf("ended MCP coordinator accepted: %s", result)
	}
}
