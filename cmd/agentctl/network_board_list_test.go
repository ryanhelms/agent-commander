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

func TestNetworkBoardListSubprocess(t *testing.T) {
	if os.Getenv("AC_TEST_BOARD_LIST_CHILD") != "1" {
		t.Skip("board subprocess")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AC_TEST_BOARD_LIST_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestNetworkBoardListCLIAndMCP(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires disposable Unix socket and stdio")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-board-list-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	launches := make(captureLaunch, 4)
	api, err := service.New(dir, launches)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, token string, input any) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(input)
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		return res
	}
	if r := request("POST", "/v1/runs", "", map[string]string{"path": dir, "task": "board listing", "client": "codex"}); r.Code != 201 {
		t.Fatalf("create run: %s", r.Body.String())
	}
	next := func() service.LaunchSpec {
		t.Helper()
		select {
		case s := <-launches:
			return s
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return service.LaunchSpec{}
		}
	}
	coordinator := next()
	if r := request("POST", "/v1/runs/"+coordinator.RunID+"/workers", coordinator.Token, map[string]string{"name": "child", "task": "review"}); r.Code != 201 {
		t.Fatalf("delegate: %s", r.Body.String())
	}
	child := next()
	socket := filepath.Join(dir, "device.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	bodies := make(chan map[string]json.RawMessage, 10)
	var calls atomic.Int32
	device := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/coordinator/board" {
			http.Error(w, "unexpected operation", 404)
			return
		}
		proof := httptest.NewRequest("GET", "/v1/network/coordinator", nil)
		for _, h := range []string{"Authorization", "X-Commander-Run", "X-Commander-Worker"} {
			proof.Header[h] = r.Header.Values(h)
		}
		res := httptest.NewRecorder()
		api.ServeHTTP(res, proof)
		if res.Code != 200 {
			http.Error(w, "denied", 403)
			return
		}
		raw, e := io.ReadAll(r.Body)
		var in map[string]json.RawMessage
		if e != nil || json.Unmarshal(raw, &in) != nil {
			http.Error(w, "invalid body", 400)
			return
		}
		bodies <- in
		if len(in) == 1 && string(in["op"]) == `"list"` {
			_, _ = w.Write([]byte(`{"workspaces":[{"id":"space"}]}`))
			return
		}
		if len(in) == 2 && string(in["op"]) == `"list"` && string(in["workspace"]) == `"space"` {
			_, _ = w.Write([]byte(`{"cards":[{"id":"card"}]}`))
			return
		}
		http.Error(w, "unexpected or write action", 400)
	})}
	go device.Serve(listener)
	t.Cleanup(func() { device.Close() })
	take := func() map[string]json.RawMessage {
		t.Helper()
		select {
		case b := <-bodies:
			return b
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return nil
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(role, run, actor, token string, args ...string) ([]byte, error) {
		t.Helper()
		encoded, _ := json.Marshal(args)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestNetworkBoardListSubprocess$")
		cmd.Env = append(os.Environ(), "AC_TEST_BOARD_LIST_CHILD=1", "AC_TEST_BOARD_LIST_ARGS="+string(encoded), "AGENT_COMMANDER_HOME="+dir, "COMMANDER_NETWORK_SOCKET="+socket, "AGENT_COMMANDER_ROLE="+role, "AGENT_COMMANDER_RUN_ID="+run, "AGENT_COMMANDER_WORKER_ID="+actor, "AGENT_COMMANDER_TOKEN="+token)
		return cmd.CombinedOutput()
	}
	mcpCmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	mcpCmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "COMMANDER_NETWORK_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+coordinator.ID, "AGENT_COMMANDER_RUN_ID="+coordinator.RunID, "AGENT_COMMANDER_TOKEN="+coordinator.Token, "AGENT_COMMANDER_ROLE=coordinator")
	client := mcp.NewClient(&mcp.Implementation{Name: "board-list-parity", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: mcpCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for _, tc := range []struct {
		name  string
		args  []string
		input map[string]string
		want  string
	}{
		{"workspaces", []string{"network-board-list"}, map[string]string{"op": "list"}, `{"workspaces":[{"id":"space"}]}`},
		{"empty workspace", []string{"network-board-list", "--workspace="}, map[string]string{"op": "list", "workspace": ""}, `{"workspaces":[{"id":"space"}]}`},
		{"cards", []string{"network-board-list", "--workspace", "space"}, map[string]string{"op": "list", "workspace": "space"}, `{"cards":[{"id":"card"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, e := command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, tc.args...)
			if e != nil || string(out) != tc.want {
				t.Fatalf("CLI: %s %v", out, e)
			}
			cli := take()
			result, e := callMCP(ctx, session, "commander_network_board", tc.input)
			if e != nil || string(result) != tc.want {
				t.Fatalf("MCP: %s %v", result, e)
			}
			managed := take()
			a, _ := json.Marshal(cli)
			b, _ := json.Marshal(managed)
			if !bytes.Equal(a, b) {
				t.Fatalf("body mismatch: %s %s", a, b)
			}
			if string(cli["op"]) != `"list"` {
				t.Fatalf("list operation must be explicit: %s", a)
			}
		})
	}
	before := calls.Load()
	if out, e := command("worker", coordinator.RunID, child.ID, child.Token, "network-board-list"); e == nil || !strings.Contains(string(out), "coordinator") {
		t.Fatalf("worker: %s %v", out, e)
	}
	if calls.Load() != before {
		t.Fatal("invalid role reached device")
	}
	if out, e := command("coordinator", coordinator.RunID, child.ID, child.Token, "network-board-list"); e == nil || !strings.Contains(string(out), "403") {
		t.Fatalf("unauthorized child: %s %v", out, e)
	}
	before = calls.Load()
	if out, e := command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, "network-board-list", "--op", "claim"); e == nil {
		t.Fatalf("write option accepted: %s", out)
	}
	if calls.Load() != before {
		t.Fatal("write option reached device")
	}
	if r := request("POST", "/v1/workers/"+coordinator.ID+"/state", coordinator.Token, map[string]string{"state": "completed"}); r.Code != 200 {
		t.Fatalf("end coordinator: %s", r.Body.String())
	}
	if out, e := command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, "network-board-list"); e == nil || !strings.Contains(string(out), "403") {
		t.Fatalf("stopped coordinator: %s %v", out, e)
	}
}

func TestNetworkBoardListLiveMCPSchema(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"coordinator", "worker"} {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_SOCKET="+os.DevNull, "COMMANDER_NETWORK_SOCKET="+os.DevNull, "AGENT_COMMANDER_WORKER_ID=w-catalog", "AGENT_COMMANDER_RUN_ID=r-catalog", "AGENT_COMMANDER_TOKEN=catalog", "AGENT_COMMANDER_ROLE="+role)
		client := mcp.NewClient(&mcp.Implementation{Name: "board-schema", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var schema []byte
		for tool, e := range session.Tools(ctx, nil) {
			if e != nil {
				t.Fatal(e)
			}
			if tool.Name == "commander_network_board" {
				schema, e = json.Marshal(tool.InputSchema)
				if e != nil {
					t.Fatal(e)
				}
			}
		}
		session.Close()
		if role == "worker" {
			if len(schema) != 0 {
				t.Fatalf("worker sees board: %s", schema)
			}
			continue
		}
		var spec struct {
			Type                 string                     `json:"type"`
			Properties           map[string]json.RawMessage `json:"properties"`
			Required             []string                   `json:"required"`
			AdditionalProperties *bool                      `json:"additionalProperties"`
		}
		if json.Unmarshal(schema, &spec) != nil || spec.Type != "object" || len(spec.Properties) != 5 || spec.Properties["op"] == nil || spec.Properties["workspace"] == nil || spec.Properties["card"] == nil || spec.Properties["result"] == nil || spec.Properties["text"] == nil || len(spec.Required) != 0 || spec.AdditionalProperties == nil || *spec.AdditionalProperties {
			t.Fatalf("changed board schema: %s", schema)
		}
	}
	cmd, ok := findCommand("network-board-list")
	if !ok || cmd.run == nil {
		t.Fatal("network board listing CLI not registered")
	}
}
