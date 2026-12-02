package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNetworkReceiptCLIImplementsLiveMCPSchema(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-receipt-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, 32)
	var count atomic.Int32
	const response = `{"ok":true,"data":{"id":"op","large":9007199254740993}}`
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Method != "POST" || r.URL.Path != "/coordinator/receipt" || r.Header.Get("Authorization") != "Bearer scoped" || r.Header.Get("X-Commander-Run") != "run-1" || r.Header.Get("X-Commander-Worker") != "worker-1" {
			http.Error(w, "binding", 403)
			return
		}
		var in struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "JSON", 400)
			return
		}
		requests <- in.ID
		switch in.ID {
		case "refuse":
			http.Error(w, "refused", 403)
		case "uncertain":
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			conn.Close()
		case "cancel":
			<-r.Context().Done()
		default:
			_, _ = io.WriteString(w, response)
		}
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	for k, v := range map[string]string{"AGENT_COMMANDER_ROLE": "coordinator", "AGENT_COMMANDER_RUN_ID": "run-1", "AGENT_COMMANDER_WORKER_ID": "worker-1", "AGENT_COMMANDER_TOKEN": "scoped", "COMMANDER_NETWORK_SOCKET": socket} {
		t.Setenv(k, v)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	child.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_SOCKET="+os.DevNull)
	client := mcp.NewClient(&mcp.Implementation{Name: "receipt-parity", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: child}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var schema struct {
		Type       string `json:"type"`
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
		Required             []string `json:"required"`
		AdditionalProperties *bool    `json:"additionalProperties"`
	}
	found := false
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name == "commander_network_receipt" {
			raw, e := json.Marshal(tool.InputSchema)
			if e != nil || json.Unmarshal(raw, &schema) != nil {
				t.Fatalf("schema %s %v", raw, e)
			}
			found = true
		}
	}
	if !found || schema.Type != "object" || len(schema.Properties) != 1 || schema.Properties["id"].Type != "string" || !reflect.DeepEqual(schema.Required, []string{"id"}) || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
		t.Fatalf("unexpected receipt schema: %+v", schema)
	}
	cmd, ok := findCommand("network-receipt")
	if !ok {
		t.Fatal("command not registered")
	}
	for _, id := range []string{"operation-123", "", "  spaced  ", "--dash", "op/with?punctuation"} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stdout
		os.Stdout = w
		err = cmd.run(ctx, commandEnv{}, []string{"network-receipt", id})
		os.Stdout = old
		w.Close()
		output, readErr := io.ReadAll(r)
		r.Close()
		if err != nil || readErr != nil || string(output) != response {
			t.Fatalf("CLI %q: %s %v %v", id, output, err, readErr)
		}
		if got := <-requests; got != id {
			t.Fatalf("CLI id %q, want %q", got, id)
		}
		got, err := callMCP(ctx, session, "commander_network_receipt", map[string]any{"id": id})
		if err != nil || string(got) != response {
			t.Fatalf("MCP %q: %s %v", id, got, err)
		}
		if got := <-requests; got != id {
			t.Fatalf("MCP id %q, want %q", got, id)
		}
	}
	before := count.Load()
	for _, args := range [][]string{{"network-receipt"}, {"network-receipt", "id", "extra"}} {
		if err := cmd.run(ctx, commandEnv{}, args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if count.Load() != before {
		t.Fatal("invalid argument count dispatched")
	}
	for _, tc := range []struct{ key, value string }{
		{"AGENT_COMMANDER_ROLE", "worker"},
		{"AGENT_COMMANDER_WORKER_ID", "../worker"},
		{"AGENT_COMMANDER_RUN_ID", "../run"},
		{"AGENT_COMMANDER_TOKEN", ""},
	} {
		original := os.Getenv(tc.key)
		t.Setenv(tc.key, tc.value)
		if err := cmd.run(ctx, commandEnv{}, []string{"network-receipt", "op"}); err == nil {
			t.Fatalf("accepted invalid %s", tc.key)
		}
		t.Setenv(tc.key, original)
	}
	if count.Load() != before {
		t.Fatal("invalid identity dispatched")
	}
	for _, id := range []string{"refuse", "uncertain"} {
		before = count.Load()
		err := cmd.run(ctx, commandEnv{}, []string{"network-receipt", id})
		if err == nil {
			t.Fatalf("%s returned success", id)
		}
		if id == "refuse" && !strings.Contains(err.Error(), "403") {
			t.Fatalf("refusal: %v", err)
		}
		if got := <-requests; got != id {
			t.Fatalf("received %q", got)
		}
		if count.Load() != before+1 {
			t.Fatalf("%s retried: %d requests", id, count.Load()-before)
		}
		before = count.Load()
		if _, err := callMCP(ctx, session, "commander_network_receipt", map[string]any{"id": id}); err == nil {
			t.Fatalf("MCP %s returned success", id)
		}
		if got := <-requests; got != id || count.Load() != before+1 {
			t.Fatalf("MCP %s: received %q, requests %d", id, got, count.Load()-before)
		}
	}
	cctx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	before = count.Load()
	go func() { done <- cmd.run(cctx, commandEnv{}, []string{"network-receipt", "cancel"}) }()
	select {
	case got := <-requests:
		if got != "cancel" {
			t.Fatal(got)
		}
	case <-ctx.Done():
		t.Fatal("no cancellation request")
	}
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("request did not cancel")
	}
	if count.Load() != before+1 {
		t.Fatal("cancelled lookup was retried")
	}
}
