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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNetworkSubmitCLIChild(t *testing.T) {
	if os.Getenv("AC_TEST_NETWORK_SUBMIT_CHILD") != "1" {
		t.Skip("CLI subprocess")
	}
	if err := run([]string{"network-submit"}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestNetworkSubmitCLIAndMCP(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires disposable Unix sockets and subprocesses")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-submit-integration-")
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
	request := func(method, path, token string, input any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(input)
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	if w := request("POST", "/v1/runs", "", map[string]string{"path": dir, "task": "submit", "client": "codex"}); w.Code != 201 {
		t.Fatalf("run: %s", w.Body)
	}
	next := func() service.LaunchSpec {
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
		t.Fatalf("delegate: %s", w.Body)
	}
	child := next()
	socket := filepath.Join(dir, "device.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	journal := map[string]string{}
	var submissions atomic.Int32
	device := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proof := httptest.NewRequest("GET", "/v1/network/coordinator", nil)
		for _, h := range []string{"Authorization", "X-Commander-Run", "X-Commander-Worker"} {
			proof.Header[h] = r.Header.Values(h)
		}
		verify := httptest.NewRecorder()
		api.ServeHTTP(verify, proof)
		if verify.Code != 200 {
			w.WriteHeader(403)
			io.WriteString(w, `{"error":"invalid coordinator"}`)
			return
		}
		if r.URL.Path != "/coordinator/submit" {
			http.Error(w, "unknown", 404)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			t.Error(err)
			return
		}
		submissions.Add(1)
		mu.Lock()
		defer mu.Unlock()
		if prev, ok := journal[in.ID]; ok && prev != string(raw) {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"submission id already binds a different intent"}`)
			return
		}
		journal[in.ID] = string(raw)
		fmt.Fprintf(w, `{"ok":true,"data":{"id":%q,"receipt":"one"}}`, in.ID)
	})}
	go device.Serve(ln)
	t.Cleanup(func() { device.Close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := func(role, runID, actor, token string) []string {
		return append(os.Environ(), "AGENT_COMMANDER_HOME="+dir, "COMMANDER_NETWORK_SOCKET="+socket, "AGENT_COMMANDER_ROLE="+role, "AGENT_COMMANDER_RUN_ID="+runID, "AGENT_COMMANDER_WORKER_ID="+actor, "AGENT_COMMANDER_TOKEN="+token)
	}
	cli := func(role, runID, actor, token, raw string) (string, error) {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestNetworkSubmitCLIChild$")
		cmd.Env = append(env(role, runID, actor, token), "AC_TEST_NETWORK_SUBMIT_CHILD=1")
		cmd.Stdin = strings.NewReader(raw)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	mcpCmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	mcpCmd.Env = append(env("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token), "AGENT_COMMANDER_TEST_MCP_CHILD=1")
	session, err := mcp.NewClient(&mcp.Implementation{Name: "submit-test", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: mcpCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	invoke := func(raw string) (string, error) {
		out, err := callMCP(ctx, session, "commander_network_submit", json.RawMessage(raw))
		return string(out), err
	}
	makeInput := func(id, value string) string {
		return fmt.Sprintf(`{"id":%q,"targets":[{"resource":"r","action":"example","payload":{"n":%s,"files":{"Readme":"one","README":"two"}}}]}`, id, value)
	}
	a := makeInput("cli-first", "9007199254740993")
	b := makeInput("mcp-first", "0.1234567890123456789")
	cliOut, err := cli("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, a)
	if err != nil {
		t.Fatalf("CLI: %s %v", cliOut, err)
	}
	mcpOut, err := invoke(a)
	if err != nil || mcpOut != cliOut {
		t.Fatalf("CLI→MCP retry: %s %v", mcpOut, err)
	}
	mcpOut, err = invoke(b)
	if err != nil {
		t.Fatalf("MCP: %s %v", mcpOut, err)
	}
	cliOut, err = cli("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, b)
	if err != nil || cliOut != mcpOut {
		t.Fatalf("MCP→CLI retry: %s %v", cliOut, err)
	}
	mu.Lock()
	saved := journal["cli-first"]
	mu.Unlock()
	if !strings.Contains(saved, `9007199254740993`) || !strings.Contains(saved, `"Readme":"one"`) || !strings.Contains(saved, `"README":"two"`) {
		t.Fatalf("intent changed: %s", saved)
	}
	changed := makeInput("cli-first", "9007199254740994")
	if out, err := cli("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, changed); err == nil || !strings.Contains(out, "different intent") {
		t.Fatalf("conflict: %s %v", out, err)
	}
	for _, tc := range []struct{ role, run, actor, token string }{{"worker", coordinator.RunID, coordinator.ID, coordinator.Token}, {"coordinator", coordinator.RunID, coordinator.ID, "bad"}, {"coordinator", coordinator.RunID, coordinator.ID, child.Token}, {"coordinator", coordinator.RunID, child.ID, child.Token}, {"coordinator", "foreign-run", coordinator.ID, coordinator.Token}} {
		before := submissions.Load()
		if out, err := cli(tc.role, tc.run, tc.actor, tc.token, a); err == nil {
			t.Fatalf("unauthorized CLI: %s", out)
		}
		if submissions.Load() != before {
			t.Fatal("unauthorized caller submitted")
		}
	}
	if w := request("POST", "/v1/workers/"+coordinator.ID+"/state", coordinator.Token, map[string]string{"state": "completed"}); w.Code != 200 {
		t.Fatalf("stop: %s", w.Body)
	}
	before := submissions.Load()
	if out, err := cli("coordinator", coordinator.RunID, coordinator.ID, coordinator.Token, a); err == nil {
		t.Fatalf("stopped CLI: %s", out)
	}
	if out, err := invoke(a); err == nil {
		t.Fatalf("stopped MCP: %s", out)
	}
	if submissions.Load() != before {
		t.Fatal("stopped coordinator submitted")
	}
}
