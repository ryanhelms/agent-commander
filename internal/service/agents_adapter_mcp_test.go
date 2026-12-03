package service

import (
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
	"agentcommander/internal/mcpbridge"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDelegationAdapterMCPSubprocess(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_DELEGATE_ADAPTER_CHILD") != "1" {
		t.Skip("delegate MCP subprocess")
	}
	client := localapi.New(os.Getenv("AGENT_COMMANDER_SOCKET"), os.Getenv("AGENT_COMMANDER_TOKEN"))
	if err := mcpbridge.Run(context.Background(), client); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestDelegationAdapterMCPUsesServiceAuthorization(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1 for Unix socket and stdio integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	f := newFixture(t)
	parent := f.run()
	sibling := f.delegate(parent, "sibling")
	dir, err := os.MkdirTemp("/tmp", "ac-op-mcp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: f.api}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	connect := func(actor, runID, token string) *mcp.ClientSession {
		t.Helper()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDelegationAdapterMCPSubprocess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_DELEGATE_ADAPTER_CHILD=1", "AGENT_COMMANDER_SOCKET="+socket,
			"AGENT_COMMANDER_WORKER_ID="+actor, "AGENT_COMMANDER_RUN_ID="+runID, "AGENT_COMMANDER_TOKEN="+token, "AGENT_COMMANDER_ROLE=worker")
		client := mcp.NewClient(&mcp.Implementation{Name: "delegate-adapter-test", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { session.Close() })
		return session
	}
	invoke := func(session *mcp.ClientSession, args map[string]string) (*mcp.CallToolResult, string) {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "commander_delegate", Arguments: args})
		if err != nil || result == nil || len(result.Content) != 1 {
			t.Fatalf("MCP delegate failed: %+v (%v)", result, err)
		}
		content, ok := result.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("unexpected MCP result content: %+v", result.Content)
		}
		return result, content.Text
	}
	args := map[string]string{"name": "reader", "task": "literal $HOME\n`task`", "client": "codex", "host": "localhost", "kind": "review", "idempotency_key": "adapter-retry"}
	caller := connect(parent.ID, parent.RunID, parent.Token)
	result, raw := invoke(caller, args)
	var first Worker
	if result.IsError || json.Unmarshal([]byte(raw), &first) != nil || first.ID == "" || first.ParentID != parent.ID || first.Task != args["task"] {
		t.Fatalf("MCP delegation changed the receipt: %+v %s", result, raw)
	}
	launched := f.launched()
	if launched.ID != first.ID || launched.Client != args["client"] || launched.Host != args["host"] || launched.Task != args["task"] {
		t.Fatalf("MCP delegation launched the wrong worker: %+v", launched)
	}
	result, raw = invoke(caller, args)
	var retry Worker
	if result.IsError || json.Unmarshal([]byte(raw), &retry) != nil || retry.ID != first.ID {
		t.Fatalf("MCP retry changed the receipt: %+v %s", result, raw)
	}
	changed := make(map[string]string, len(args))
	for key, value := range args {
		changed[key] = value
	}
	changed["task"] = "different"
	result, raw = invoke(caller, changed)
	if !result.IsError || !strings.Contains(raw, "(409)") {
		t.Fatalf("changed retry did not conflict: %+v %s", result, raw)
	}
	for _, tc := range []struct{ actor, run, token, want string }{
		{sibling.ID, parent.RunID, parent.Token, "(403)"},
		{parent.ID, parent.RunID, "invalid-token", "(401)"},
		{parent.ID, "missing", parent.Token, "(404)"},
	} {
		result, raw = invoke(connect(tc.actor, tc.run, tc.token), args)
		if !result.IsError || !strings.Contains(raw, tc.want) {
			t.Fatalf("MCP caller failure changed, want %s: %+v %s", tc.want, result, raw)
		}
	}
}
