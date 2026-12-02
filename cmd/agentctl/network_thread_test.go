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

func TestNetworkThreadSubprocess(t *testing.T) {
	if os.Getenv("AC_TEST_NETWORK_THREAD_CHILD") != "1" {
		t.Skip("thread subprocess")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AC_TEST_NETWORK_THREAD_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestNetworkThreadCLIAndMCP(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires Unix socket and stdio")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-net-thread-")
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
	if r := request("POST", "/v1/runs", "", map[string]string{"path": dir, "task": "thread", "client": "codex"}); r.Code != 201 {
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
	bodies := make(chan map[string]json.RawMessage, 20)
	receiveBody := func(t *testing.T) map[string]json.RawMessage {
		t.Helper()
		select {
		case body := <-bodies:
			return body
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return nil
		}
	}
	var calls atomic.Int32
	var fail atomic.Bool
	device := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/coordinator/thread" {
			http.Error(w, "unexpected operation", 404)
			return
		}
		proof := httptest.NewRequest("GET", "/v1/network/coordinator", nil)
		for _, h := range []string{"Authorization", "X-Commander-Run", "X-Commander-Worker"} {
			proof.Header[h] = r.Header.Values(h)
		}
		result := httptest.NewRecorder()
		api.ServeHTTP(result, proof)
		if result.Code != 200 {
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
		if fail.Load() {
			http.Error(w, "uncertain", 500)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})}
	go device.Serve(listener)
	t.Cleanup(func() { device.Close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(role, run, actor, token string, args ...string) ([]byte, error) {
		t.Helper()
		encoded, _ := json.Marshal(args)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestNetworkThreadSubprocess$")
		cmd.Env = append(os.Environ(), "AC_TEST_NETWORK_THREAD_CHILD=1", "AC_TEST_NETWORK_THREAD_ARGS="+string(encoded), "AGENT_COMMANDER_HOME="+dir, "COMMANDER_NETWORK_SOCKET="+socket, "AGENT_COMMANDER_ROLE="+role, "AGENT_COMMANDER_RUN_ID="+run, "AGENT_COMMANDER_WORKER_ID="+actor, "AGENT_COMMANDER_TOKEN="+token)
		return cmd.CombinedOutput()
	}
	mcpCmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	mcpCmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "COMMANDER_NETWORK_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+coordinator.ID, "AGENT_COMMANDER_RUN_ID="+coordinator.RunID, "AGENT_COMMANDER_TOKEN="+coordinator.Token, "AGENT_COMMANDER_ROLE=coordinator")
	client := mcp.NewClient(&mcp.Implementation{Name: "thread-parity", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: mcpCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for _, tc := range []struct {
		name     string
		args     []string
		input    map[string]string
		wantText *string
	}{
		{"omitted", []string{"network-thread", "req-1"}, map[string]string{"request": "req-1"}, nil},
		{"empty", []string{"network-thread", "--text=", "req-1"}, map[string]string{"request": "req-1", "text": ""}, ptrThread("")},
		{"comment", []string{"network-thread", "--text", "literal $HOME\n`quoted`", "req-1"}, map[string]string{"request": "req-1", "text": "literal $HOME\n`quoted`"}, ptrThread("literal $HOME\n`quoted`")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, e := command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, tc.args...)
			if e != nil || string(out) != `{"ok":true}` {
				t.Fatalf("CLI: %s %v", out, e)
			}
			cli := receiveBody(t)
			result, e := callMCP(ctx, session, "commander_network_thread", tc.input)
			if e != nil || !bytes.Equal(result, out) {
				t.Fatalf("MCP: %s %v", result, e)
			}
			fromMCP := receiveBody(t)
			if string(cli["request"]) != `"req-1"` || !bytes.Equal(cli["request"], fromMCP["request"]) {
				t.Fatalf("request mismatch: %s %s", cli, fromMCP)
			}
			value, present := cli["text"]
			mcpValue, mcpPresent := fromMCP["text"]
			if present != (tc.wantText != nil) || present != mcpPresent || !bytes.Equal(value, mcpValue) {
				t.Fatalf("text mismatch CLI %s MCP %s", cli, fromMCP)
			}
			if present {
				var text string
				if json.Unmarshal(value, &text) != nil || text != *tc.wantText {
					t.Fatalf("text: %s", value)
				}
			}
		})
	}
	before := calls.Load()
	if out, e := command("worker", coordinator.RunID, child.ID, child.Token, "network-thread", "req-1"); e == nil || !strings.Contains(string(out), "coordinator") {
		t.Fatalf("worker: %s %v", out, e)
	}
	if calls.Load() != before {
		t.Fatal("invalid role reached device")
	}
	if out, e := command("coordinator", coordinator.RunID, child.ID, child.Token, "network-thread", "req-1"); e == nil || !strings.Contains(string(out), "403") {
		t.Fatalf("unauthorized worker: %s %v", out, e)
	}
	if out, e := command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, "network-thread"); e == nil || !strings.Contains(string(out), "usage:") {
		t.Fatalf("missing argument: %s %v", out, e)
	}
	fail.Store(true)
	before = calls.Load()
	out, e := command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, "network-thread", "--text", "a comment", "req-1")
	if e == nil || !strings.Contains(string(out), "may have been posted") || calls.Load() != before+1 {
		t.Fatalf("uncertain write/no retry: %s %v calls=%d", out, e, calls.Load()-before)
	}
	receiveBody(t)
	fail.Store(false)
	// A closed stdout must not conceal that a comment may have succeeded.
	encoded, _ := json.Marshal([]string{"network-thread", "--text", "posted", "req-1"})
	closed := exec.CommandContext(ctx, exe, "-test.run=^TestNetworkThreadSubprocess$")
	closed.Env = append(os.Environ(), "AC_TEST_NETWORK_THREAD_CHILD=1", "AC_TEST_NETWORK_THREAD_ARGS="+string(encoded), "AGENT_COMMANDER_HOME="+dir, "COMMANDER_NETWORK_SOCKET="+socket, "AGENT_COMMANDER_ROLE=coordinator", "AGENT_COMMANDER_RUN_ID="+coordinator.RunID, "AGENT_COMMANDER_WORKER_ID="+coordinator.ID, "AGENT_COMMANDER_TOKEN="+coordinator.Token)
	var stderr bytes.Buffer
	closed.Stderr = &stderr
	pipe, err := closed.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := pipe.Close(); err != nil {
		t.Fatal(err)
	}
	if err := closed.Run(); err == nil || !strings.Contains(stderr.String(), "may have been posted") {
		t.Fatalf("closed stdout: %s (%v)", stderr.String(), err)
	}
	receiveBody(t)
	if r := request("POST", "/v1/workers/"+coordinator.ID+"/state", coordinator.Token, map[string]string{"state": "completed"}); r.Code != 200 {
		t.Fatalf("end coordinator: %s", r.Body.String())
	}
	if out, err := command("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, "network-thread", "req-1"); err == nil || !strings.Contains(string(out), "403") {
		t.Fatalf("stopped coordinator: %s (%v)", out, err)
	}
}

func ptrThread(s string) *string { return &s }

func TestNetworkThreadCLIImplementsAdvertisedMCPFields(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"coordinator", "worker"} {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_SOCKET="+os.DevNull, "COMMANDER_NETWORK_SOCKET="+os.DevNull, "AGENT_COMMANDER_WORKER_ID=w-catalog", "AGENT_COMMANDER_RUN_ID=r-catalog", "AGENT_COMMANDER_TOKEN=catalog", "AGENT_COMMANDER_ROLE="+role)
		client := mcp.NewClient(&mcp.Implementation{Name: "thread-schema", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var schema []byte
		for tool, e := range session.Tools(ctx, nil) {
			if e != nil {
				t.Fatal(e)
			}
			if tool.Name == "commander_network_thread" {
				schema, e = json.Marshal(tool.InputSchema)
				if e != nil {
					t.Fatal(e)
				}
			}
		}
		session.Close()
		if role == "worker" {
			if len(schema) != 0 {
				t.Fatalf("worker sees thread: %s", schema)
			}
			continue
		}
		var spec struct {
			Type                 string                     `json:"type"`
			Properties           map[string]json.RawMessage `json:"properties"`
			Required             []string                   `json:"required"`
			AdditionalProperties *bool                      `json:"additionalProperties"`
		}
		if json.Unmarshal(schema, &spec) != nil || spec.Type != "object" || len(spec.Properties) != 2 || spec.Properties["request"] == nil || spec.Properties["text"] == nil || len(spec.Required) != 1 || spec.Required[0] != "request" || spec.AdditionalProperties == nil || *spec.AdditionalProperties {
			t.Fatalf("changed thread schema: %s", schema)
		}
	}
	cmd, ok := findCommand("network-thread")
	if !ok || cmd.run == nil {
		t.Fatal("network thread CLI not registered")
	}
}
