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
	"slices"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSendCall(t *testing.T) {
	call, err := sendCall([]string{"send", "--idempotency-key", "key", "w-1", "literal $HOME", "--idempotency-key", "`value`"})
	if err != nil {
		t.Fatal(err)
	}
	input, ok := call.input.(map[string]string)
	if !ok || call.method != "POST" || call.path != "/v1/workers/w-1/messages" || input["idempotency_key"] != "key" || input["text"] != "literal $HOME --idempotency-key `value`" {
		t.Fatalf("unexpected call: %#v", call)
	}
	for _, args := range [][]string{
		{"send"}, {"send", "w-1"}, {"send", "--unknown", "w-1", "text"},
		{"send", "--idempotency-key"}, {"send", "../other", "text"},
		{"send", "--idempotency-key", "one", "--idempotency-key", "two", "w-1", "text"},
	} {
		if _, err := sendCall(args); err == nil {
			t.Errorf("accepted invalid arguments %q", args)
		}
	}
}

// Exercise the normal CLI process without allowing the test harness to append
// its PASS banner to the JSON result.
func TestSendSubprocess(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_SEND_CHILD") != "1" {
		t.Skip("send subprocess")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AGENT_COMMANDER_TEST_SEND_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestSendCLIAndMCP(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1 for Unix socket and stdio integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-send-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	launches := make(captureLaunch, 3)
	handler, err := service.New(dir, launches)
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
		spec := nextLaunch()
		workerAPI := localapi.New(socket, spec.Token)
		base := "/v1/workers/" + spec.ID
		call(workerAPI, "POST", base+"/state", map[string]string{"state": "working"}, nil)
		call(workerAPI, "POST", base+"/control/ready", struct{}{}, nil)
		return spec
	}
	worker, neighbor := delegate("target"), delegate("neighbor")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(token string, args ...string) ([]byte, error) {
		t.Helper()
		encoded, _ := json.Marshal(args)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSendSubprocess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_SEND_CHILD=1", "AGENT_COMMANDER_TEST_SEND_ARGS="+string(encoded),
			"AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_TOKEN="+token)
		return cmd.CombinedOutput()
	}
	const text = "literal $HOME and `backticks`\nsecond line"
	args := []string{"send", "--idempotency-key", "retry-key", worker.ID, text}
	output, err := command(coordinator.Token, args...)
	if err != nil {
		t.Fatalf("send: %s (%v)", output, err)
	}
	var first service.WorkerFollowUp
	if err := json.Unmarshal(output, &first); err != nil || first.ID == "" || first.Text != text || first.Status != "queued" {
		t.Fatalf("unexpected receipt: %s (%v)", output, err)
	}
	replay, err := command(coordinator.Token, args...)
	if err != nil {
		t.Fatalf("retry: %s (%v)", replay, err)
	}
	var second service.WorkerFollowUp
	if err := json.Unmarshal(replay, &second); err != nil || second.ID != first.ID {
		t.Fatalf("retry did not return original receipt: %s (%v)", replay, err)
	}
	if output, err := command(coordinator.Token, "send", "--idempotency-key", "retry-key", worker.ID, "changed"); err == nil || !strings.Contains(string(output), "(409)") {
		t.Fatalf("changed retry was not rejected: %s (%v)", output, err)
	}
	if output, err := command(neighbor.Token, "send", worker.ID, "unauthorized"); err == nil || !strings.Contains(string(output), "(403)") {
		t.Fatalf("unrelated worker was not rejected: %s (%v)", output, err)
	}
	if output, err := command(coordinator.Token, "send", "--idempotency-key", "", neighbor.ID, "without a key"); err != nil || !strings.Contains(string(output), "without a key") {
		t.Fatalf("send with empty key: %s (%v)", output, err)
	}

	// Inspect and call the actual managed MCP server. Its three input fields
	// are exercised through the corresponding CLI arguments above.
	mcpCmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	mcpCmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket,
		"AGENT_COMMANDER_WORKER_ID="+coordinator.ID, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+coordinator.Token, "AGENT_COMMANDER_ROLE=coordinator")
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "send-parity-test", Version: "1"}, nil)
	session, err := mcpClient.Connect(ctx, &mcp.CommandTransport{Command: mcpCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var found bool
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name != "commander_send" {
			continue
		}
		found = true
		data, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		}
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		if len(schema.Properties) != 3 || schema.Properties["worker_id"] == nil || schema.Properties["text"] == nil || schema.Properties["idempotency_key"] == nil || !slices.Contains(schema.Required, "worker_id") || !slices.Contains(schema.Required, "text") || slices.Contains(schema.Required, "idempotency_key") {
			t.Fatalf("MCP send schema changed without CLI parity: %s", data)
		}
		for name, raw := range schema.Properties {
			var property struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(raw, &property) != nil || property.Type != "string" {
				t.Errorf("MCP send field %s no longer accepts a string: %s", name, raw)
			}
		}
	}
	if !found {
		t.Fatal("managed MCP server did not advertise commander_send")
	}
	raw, err := callMCP(ctx, session, "commander_send", map[string]string{"worker_id": worker.ID, "text": text, "idempotency_key": "retry-key"})
	if err != nil || json.Unmarshal(raw, &second) != nil || second.ID != first.ID {
		t.Fatalf("MCP retry did not find CLI receipt: %s (%v)", raw, err)
	}
	// An empty key opts out of receipts; the second submission sees the
	// already-queued follow-up instead of replaying the first one.
	if raw, err := callMCP(ctx, session, "commander_send", map[string]string{"worker_id": neighbor.ID, "text": "without a key", "idempotency_key": ""}); err == nil || !strings.Contains(err.Error(), "(409)") {
		t.Fatalf("empty key unexpectedly replayed a receipt: %s (%v)", raw, err)
	}
	spaceWorker := delegate("whitespace-key")
	output, err = command(coordinator.Token, "send", "--idempotency-key", "  ", spaceWorker.ID, "space-key message")
	var spaceReceipt service.WorkerFollowUp
	if err != nil || json.Unmarshal(output, &spaceReceipt) != nil || spaceReceipt.ID == "" {
		t.Fatalf("send with whitespace key: %s (%v)", output, err)
	}
	raw, err = callMCP(ctx, session, "commander_send", map[string]string{"worker_id": spaceWorker.ID, "text": "space-key message", "idempotency_key": "  "})
	var spaceReplay service.WorkerFollowUp
	if err != nil || json.Unmarshal(raw, &spaceReplay) != nil || spaceReplay.ID != spaceReceipt.ID {
		t.Fatalf("MCP did not recover whitespace-key receipt: %s (%v)", raw, err)
	}
	if raw, err := callMCP(ctx, session, "commander_send", map[string]string{"worker_id": spaceWorker.ID, "text": "changed", "idempotency_key": "  "}); err == nil || !strings.Contains(err.Error(), "(409)") {
		t.Fatalf("whitespace key accepted a different intent: %s (%v)", raw, err)
	}

	path := "/v1/workers/" + worker.ID
	call(owner, "POST", path+"/control", map[string]any{"held": true, "generation": 1}, nil)
	if output, err := command(coordinator.Token, "send", worker.ID, "blocked"); err == nil || !strings.Contains(string(output), "(409)") {
		t.Fatalf("held worker accepted managed send: %s (%v)", output, err)
	}
	if output, err := command("", "follow-up", worker.ID, "2", "owner follow-up"); err != nil || !strings.Contains(string(output), "owner follow-up") {
		t.Fatalf("existing owner follow-up changed: %s (%v)", output, err)
	}
}
