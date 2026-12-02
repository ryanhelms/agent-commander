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
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWaitSubprocess(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_WAIT_CHILD") != "1" {
		t.Skip("wait subprocess")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AGENT_COMMANDER_TEST_WAIT_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestWaitCLIAndMCP(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1 for Unix socket and stdio integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-cli-wait-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	launches := make(captureLaunch, 3)
	var watch atomic.Bool
	observed := make(chan struct{}, 1)
	startService := func() *http.Server {
		t.Helper()
		handler, err := service.New(dir, launches)
		if err != nil {
			t.Fatal(err)
		}
		listener, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			handler.ServeHTTP(w, r)
			if r.Method == "GET" && strings.Contains(r.URL.Path, "/questions/") && watch.CompareAndSwap(true, false) {
				observed <- struct{}{}
			}
		})}
		go server.Serve(listener)
		t.Cleanup(func() { server.Close() })
		return server
	}
	server := startService()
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
	worker, sibling := delegate("requester"), delegate("sibling")
	workerAPI := localapi.New(socket, worker.Token)
	workerPath := "/v1/workers/" + worker.ID
	var q service.Question
	call(workerAPI, "POST", workerPath+"/questions", map[string]string{"question": "Which option?"}, &q)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(workerID, token string, args ...string) *exec.Cmd {
		t.Helper()
		encoded, _ := json.Marshal(args)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWaitSubprocess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_WAIT_CHILD=1", "AGENT_COMMANDER_TEST_WAIT_ARGS="+string(encoded),
			"AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+workerID, "AGENT_COMMANDER_TOKEN="+token,
			"AGENT_COMMANDER_PERSISTENT_SSH_WAIT=0")
		return cmd
	}
	output, err := command(worker.ID, worker.Token, "wait", "--timeout-seconds", "1", q.ID).CombinedOutput()
	var got service.Question
	if err != nil || json.Unmarshal(output, &got) != nil || got.ID != q.ID || got.Status != "pending" {
		t.Fatalf("pending wait: %s (%v)", output, err)
	}
	for _, caller := range []struct{ workerID, token, message string }{
		{worker.ID, "", "credential"}, {worker.ID, sibling.Token, "(403)"}, {sibling.ID, sibling.Token, "(404)"}, {"../bad", worker.Token, "identity"},
	} {
		output, err := command(caller.workerID, caller.token, "wait", "--timeout-seconds", "1", q.ID).CombinedOutput()
		if err == nil || !strings.Contains(string(output), caller.message) {
			t.Fatalf("invalid wait scope was not refused: %s (%v)", output, err)
		}
	}
	// Answer only after the CLI has observed its first pending response.
	watch.Store(true)
	cmd := command(worker.ID, worker.Token, "wait", "--timeout-seconds", "5", q.ID)
	var result bytes.Buffer
	cmd.Stdout, cmd.Stderr = &result, &result
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-observed:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	call(owner, "POST", "/v1/requests/"+q.ID+"/reply", map[string]string{"answer": "first option"}, nil)
	if err := cmd.Wait(); err != nil || json.Unmarshal(result.Bytes(), &got) != nil || got.ID != q.ID || got.Status != "answered" || got.Answer != "first option" {
		t.Fatalf("wait did not catch the answer: %s (%v)", result.String(), err)
	}
	mcpCmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	mcpCmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket,
		"AGENT_COMMANDER_WORKER_ID="+worker.ID, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+worker.Token, "AGENT_COMMANDER_ROLE=worker")
	client := mcp.NewClient(&mcp.Implementation{Name: "wait-cli-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: mcpCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	raw, err := callMCP(ctx, session, "commander_wait", map[string]any{"request_id": q.ID, "timeout_seconds": 1})
	if err != nil || json.Unmarshal(raw, &got) != nil || got.ID != q.ID || got.Status != "answered" || got.Answer != "first option" {
		t.Fatalf("MCP did not recover the same answer: %s (%v)", raw, err)
	}
	var cancelled service.Question
	call(workerAPI, "POST", workerPath+"/questions", map[string]string{"question": "Obsolete?"}, &cancelled)
	call(workerAPI, "POST", workerPath+"/questions/"+cancelled.ID+"/withdraw", nil, nil)
	output, err = command(worker.ID, worker.Token, "wait", "--timeout-seconds", "1", cancelled.ID).CombinedOutput()
	if err != nil || json.Unmarshal(output, &got) != nil || got.ID != cancelled.ID || got.Status != "cancelled" {
		t.Fatalf("CLI did not recover cancelled question: %s (%v)", output, err)
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	startService()
	output, err = command(worker.ID, worker.Token, "wait", "--timeout-seconds", "1", q.ID).CombinedOutput()
	if err != nil || json.Unmarshal(output, &got) != nil || got.ID != q.ID || got.Status != "answered" || got.Answer != "first option" {
		t.Fatalf("restart lost question result: %s (%v)", output, err)
	}
}
