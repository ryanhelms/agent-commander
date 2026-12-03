package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDelegateCLI(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want map[string]string
	}{
		{"legacy", []string{"delegate", "r-1", "w-1", "reader", "Check", "--client", "literal"}, map[string]string{
			"parent_id": "w-1", "name": "reader", "task": "Check --client literal",
		}},
		{"options", []string{"delegate", "--client", "codex", "--host", "builder", "--kind", "review", "--idempotency-key", "retry-1", "r-1", "w-1", "reader", "Keep $HOME", "and\n`quotes`"}, map[string]string{
			"parent_id": "w-1", "name": "reader", "task": "Keep $HOME and\n`quotes`", "client": "codex", "host": "builder", "kind": "review", "idempotency_key": "retry-1",
		}},
		{"coding legacy", []string{"delegate-coding", "r-1", "w-1", "writer", "Implement"}, map[string]string{
			"parent_id": "w-1", "name": "writer", "task": "Implement", "kind": "coding",
		}},
		{"coding options", []string{"delegate-coding", "--kind=coding", "--client=claude", "--host=builder", "--idempotency-key=retry-2", "r-1", "w-1", "writer", "Implement"}, map[string]string{
			"parent_id": "w-1", "name": "writer", "task": "Implement", "kind": "coding", "client": "claude", "host": "builder", "idempotency_key": "retry-2",
		}},
		{"explicit end of options", []string{"delegate", "--", "r-1", "w-1", "reader", "--kind", "review"}, map[string]string{
			"parent_id": "w-1", "name": "reader", "task": "--kind review",
		}},
		{"explicit empty options", []string{"delegate", "--client=", "--host=", "--kind=", "--idempotency-key=", "r-1", "w-1", "reader", "task"}, map[string]string{
			"parent_id": "w-1", "name": "reader", "task": "task",
		}},
		{"whitespace options", []string{"delegate", "--client", " ", "--host", " ", "--kind", " ", "--idempotency-key", " ", "r-1", "w-1", "reader", "task"}, map[string]string{
			"parent_id": "w-1", "name": "reader", "task": "task", "client": " ", "host": " ", "kind": " ", "idempotency_key": " ",
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			call, err := delegateCall(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if call.method != "POST" || call.path != "/v1/runs/r-1/workers" || !reflect.DeepEqual(call.input, tc.want) {
				t.Fatalf("unexpected call: %+v; want %#v", call, tc.want)
			}
		})
	}

	for _, args := range [][]string{
		{"delegate"},
		{"delegate", "--host"},
		{"delegate", "--unknown", "x", "r-1", "w-1", "name", "task"},
		{"delegate", "r-1", "w-1", "name"},
		{"delegate-coding", "--kind", "review", "r-1", "w-1", "name", "task"},
	} {
		if _, err := delegateCall(args); err == nil {
			t.Errorf("accepted invalid arguments %q", args)
		}
	}
}

func TestDelegateCLIProcess(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_DELEGATE_CHILD") != "1" {
		t.Skip("delegate test subprocess")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AGENT_COMMANDER_TEST_DELEGATE_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestDelegateCLIRetry(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1 for the Unix socket integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-delegate-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	launched := make(captureLaunch, 3)
	handler, err := service.New(dir, launched)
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
	api := localapi.New(socket, "")
	raw, err := api.Do(ctx, "POST", "/v1/runs", map[string]string{"path": dir, "task": "Coordinate", "client": "claude"})
	if err != nil {
		t.Fatal(err)
	}
	var runInfo service.Run
	if err := json.Unmarshal(raw, &runInfo); err != nil {
		t.Fatal(err)
	}
	var coordinator service.LaunchSpec
	select {
	case coordinator = <-launched:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	args := []string{"delegate", "--client", "codex", "--host", "localhost", "--kind", "review", "--idempotency-key", "same-request", runInfo.ID, runInfo.CoordinatorID, "reader", "Keep $HOME", "and\n`quotes`"}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	invoke := func(token string, args []string) ([]byte, error) {
		t.Helper()
		encoded, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, executable, "-test.run=^TestDelegateCLIProcess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_DELEGATE_CHILD=1", "AGENT_COMMANDER_TEST_DELEGATE_ARGS="+string(encoded),
			"AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_TOKEN="+token)
		return cmd.CombinedOutput()
	}
	first, err := invoke("", args)
	if err != nil {
		t.Fatalf("first delegation: %v: %s", err, first)
	}
	var worker service.Worker
	if err := json.Unmarshal(first, &worker); err != nil {
		t.Fatalf("first delegation result: %v: %s", err, first)
	}
	select {
	case spec := <-launched:
		if spec.ID != worker.ID || spec.Client != "codex" || spec.Host != "localhost" || spec.Task != "Keep $HOME and\n`quotes`" {
			t.Fatalf("wrong launched worker: %+v", spec)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	second, err := invoke("", args)
	if err != nil {
		t.Fatalf("retried delegation: %v: %s", err, second)
	}
	var retried service.Worker
	if err := json.Unmarshal(second, &retried); err != nil || retried.ID != worker.ID {
		t.Fatalf("retry returned a different worker: %s (%v)", second, err)
	}
	changed := append([]string(nil), args...)
	changed[len(changed)-1] = "different task"
	if output, err := invoke("", changed); err == nil || !strings.Contains(string(output), "idempotency key already used for another operation") {
		t.Fatalf("retry with changed task did not report a conflict: %s (%v)", output, err)
	}
	if len(launched) != 0 {
		t.Fatal("retry launched a second worker")
	}
	// The same key belongs to a different receipt when the authenticated
	// coordinator, rather than the local owner, performs the request.
	managed, err := invoke(coordinator.Token, args)
	if err != nil {
		t.Fatalf("managed delegation: %v: %s", err, managed)
	}
	var managedWorker service.Worker
	if err := json.Unmarshal(managed, &managedWorker); err != nil || managedWorker.ID == "" || managedWorker.ID == worker.ID {
		t.Fatalf("managed principal did not receive its own worker: %s (%v)", managed, err)
	}
	select {
	case spec := <-launched:
		if spec.ID != managedWorker.ID {
			t.Fatalf("managed launch ID %q differs from receipt %q", spec.ID, managedWorker.ID)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	managedRetry, err := invoke(coordinator.Token, args)
	var managedAgain service.Worker
	if err != nil || json.Unmarshal(managedRetry, &managedAgain) != nil || managedAgain.ID != managedWorker.ID {
		t.Fatalf("managed retry did not return its own receipt: %s (%v)", managedRetry, err)
	}
	if len(launched) != 0 {
		t.Fatal("managed retry launched a second worker")
	}
	// The real MCP adapter and registered CLI share the same actor and retry
	// receipt, even though their established empty-option wire forms differ.
	mcpCommand := exec.CommandContext(ctx, executable, "-test.run=^TestMCPSubprocess$")
	mcpCommand.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir,
		"AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_TOKEN="+coordinator.Token,
		"AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_WORKER_ID="+coordinator.ID, "AGENT_COMMANDER_ROLE=worker")
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "delegate-parity", Version: "1"}, nil)
	mcpSession, err := mcpClient.Connect(ctx, &mcp.CommandTransport{Command: mcpCommand}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mcpSession.Close()
	mcpArgs := map[string]string{"name": "reader", "task": "Keep $HOME and\n`quotes`", "client": "codex", "host": "localhost", "kind": "review", "idempotency_key": "same-request"}
	mcpResult, err := callMCP(ctx, mcpSession, "commander_delegate", mcpArgs)
	var mcpWorker service.Worker
	if err != nil || json.Unmarshal(mcpResult, &mcpWorker) != nil || mcpWorker.ID != managedWorker.ID {
		t.Fatalf("MCP did not recover the CLI receipt: %s (%v)", mcpResult, err)
	}
	mcpArgs["task"] = "changed"
	if result, err := callMCP(ctx, mcpSession, "commander_delegate", mcpArgs); err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("MCP changed retry did not conflict: %s (%v)", result, err)
	}
	foreignParent := append([]string(nil), args...)
	foreignParent[len(foreignParent)-4] = worker.ID
	if output, err := invoke(coordinator.Token, foreignParent); err == nil || !strings.Contains(string(output), "403") {
		t.Fatalf("managed CLI accepted another parent: %s (%v)", output, err)
	}
	defaultArgs := []string{"delegate", "--idempotency-key", "defaults", runInfo.ID, coordinator.ID, "defaults", "check defaults"}
	defaultResult, err := invoke(coordinator.Token, defaultArgs)
	var defaultWorker service.Worker
	if err != nil || json.Unmarshal(defaultResult, &defaultWorker) != nil || defaultWorker.ID == "" {
		t.Fatalf("CLI default delegation: %s (%v)", defaultResult, err)
	}
	select {
	case spec := <-launched:
		if spec.ID != defaultWorker.ID || spec.Client != "claude" || spec.Host != "localhost" {
			t.Fatalf("default delegation changed effective launch: %+v", spec)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defaultMCP, err := callMCP(ctx, mcpSession, "commander_delegate", map[string]string{"name": "defaults", "task": "check defaults", "idempotency_key": "defaults"})
	var defaultMCPWorker service.Worker
	if err != nil || json.Unmarshal(defaultMCP, &defaultMCPWorker) != nil || defaultMCPWorker.ID != defaultWorker.ID {
		t.Fatalf("MCP default retry did not recover CLI receipt: %s (%v)", defaultMCP, err)
	}
	if len(launched) != 0 {
		t.Fatal("cross-adapter retry or denied request launched another worker")
	}
	state, err := api.Do(ctx, "GET", "/v1/runs/"+runInfo.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(state, &runInfo); err != nil || len(runInfo.Workers) != 4 {
		t.Fatalf("unexpected run state after retry: %s (%v)", state, err)
	}
}
