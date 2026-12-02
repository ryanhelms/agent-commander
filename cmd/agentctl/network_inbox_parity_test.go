package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNetworkInboxCLIImplementsLiveMCPSchema(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-inbox-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "network.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	requests := make(chan map[string]any, 32)
	const response = `{"ok":true,"data":{"messages":[{"id":"m1","count":9007199254740993}],"truncated":false}}`
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/coordinator/inbox" || r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("X-Commander-Run") != "run-1" || r.Header.Get("X-Commander-Worker") != "worker-1" {
			http.Error(w, "bad binding", http.StatusForbidden)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad JSON", 400)
			return
		}
		requests <- body
		_, _ = io.WriteString(w, response)
	})}
	go server.Serve(l)
	defer server.Close()
	for key, value := range map[string]string{"AGENT_COMMANDER_ROLE": "coordinator", "AGENT_COMMANDER_RUN_ID": "run-1", "AGENT_COMMANDER_WORKER_ID": "worker-1", "AGENT_COMMANDER_TOKEN": "test-token", "COMMANDER_NETWORK_SOCKET": socket} {
		t.Setenv(key, value)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	child.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_SOCKET="+os.DevNull)
	client := mcp.NewClient(&mcp.Implementation{Name: "inbox-parity", Version: "1"}, nil)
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
		if tool.Name == "commander_network_inbox" {
			raw, err := json.Marshal(tool.InputSchema)
			if err != nil || json.Unmarshal(raw, &schema) != nil {
				t.Fatalf("schema: %s %v", raw, err)
			}
			found = true
		}
	}
	if !found || schema.Type != "object" || len(schema.Required) != 0 || len(schema.Properties) != 2 || schema.Properties["afterMessageId"].Type != "string" || schema.Properties["waitSeconds"].Type != "integer" || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
		t.Fatalf("unexpected inbox schema: %+v", schema)
	}
	if _, ok := findCommand("network-inbox"); !ok {
		t.Fatal("inbox command not registered")
	}
	cases := []struct {
		args  []string
		input map[string]any
		want  map[string]any
	}{
		{[]string{"network-inbox"}, map[string]any{}, map[string]any{}},
		{[]string{"network-inbox", "--after-message-id", "", "--wait-seconds", "0"}, map[string]any{"afterMessageId": "", "waitSeconds": 0}, map[string]any{}},
		{[]string{"network-inbox", "--after-message-id", "m1", "--wait-seconds", "1"}, map[string]any{"afterMessageId": "m1", "waitSeconds": 1}, map[string]any{"afterMessageId": "m1", "waitSeconds": float64(1)}},
		{[]string{"network-inbox", "--wait-seconds=10"}, map[string]any{"waitSeconds": 10}, map[string]any{"waitSeconds": float64(10)}},
		{[]string{"network-inbox", "--wait-seconds=-1"}, map[string]any{"waitSeconds": -1}, map[string]any{"waitSeconds": float64(-1)}},
		{[]string{"network-inbox", "--wait-seconds=11"}, map[string]any{"waitSeconds": 11}, map[string]any{"waitSeconds": float64(11)}},
	}
	for _, tc := range cases {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stdout
		os.Stdout = w
		err = run(tc.args)
		os.Stdout = old
		w.Close()
		out, readErr := io.ReadAll(r)
		r.Close()
		if err != nil || readErr != nil || string(out) != response {
			t.Fatalf("CLI %v: %s %v %v", tc.args, out, err, readErr)
		}
		if got := <-requests; !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("CLI %v: got %v want %v", tc.args, got, tc.want)
		}
		got, err := callMCP(ctx, session, "commander_network_inbox", tc.input)
		if err != nil || string(got) != response {
			t.Fatalf("MCP %v: %s %v", tc.input, got, err)
		}
		if got := <-requests; !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("MCP %v: got %v want %v", tc.input, got, tc.want)
		}
	}
	for _, args := range [][]string{{"network-inbox", "--after-message-id"}, {"network-inbox", "--wait-seconds"}, {"network-inbox", "--wait-seconds=NaN"}, {"network-inbox", "extra"}} {
		if err := run(args); err == nil {
			t.Fatalf("accepted invalid arguments %v", args)
		}
	}
	select {
	case req := <-requests:
		t.Fatalf("invalid arguments dispatched: %v", req)
	default:
	}
}
