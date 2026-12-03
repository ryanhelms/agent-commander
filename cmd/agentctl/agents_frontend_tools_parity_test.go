package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFrontendToolsCLIImplementsLiveMCPSchema(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-frontend-list-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var listCalls, readyCalls atomic.Int32
	const response = `[{"name":"example","parameters":{"type":"object","maximum":9007199254740993}}]`
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer scoped" {
			http.Error(w, "denied", 403)
			return
		}
		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/workers/w-1/frontend-tools/ready":
			readyCalls.Add(1)
			_, _ = io.WriteString(w, `{}`)
		case r.Method == "GET" && r.URL.Path == "/v1/workers/w-1/frontend-tools":
			listCalls.Add(1)
			_, _ = io.WriteString(w, response)
		default:
			http.Error(w, "unexpected", 404)
		}
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	for k, v := range map[string]string{"AGENT_COMMANDER_HOME": dir, "AGENT_COMMANDER_SOCKET": socket, "AGENT_COMMANDER_WORKER_ID": "w-1", "AGENT_COMMANDER_RUN_ID": "r-1", "AGENT_COMMANDER_TOKEN": "scoped"} {
		t.Setenv(k, v)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"worker", "coordinator"} {
		child := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
		child.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_ROLE="+role)
		client := mcp.NewClient(&mcp.Implementation{Name: "frontend-list-parity", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.CommandTransport{Command: child}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Type                 string         `json:"type"`
			Properties           map[string]any `json:"properties"`
			Required             []string       `json:"required"`
			AdditionalProperties *bool          `json:"additionalProperties"`
		}
		found := false
		for tool, err := range session.Tools(ctx, nil) {
			if err != nil {
				t.Fatal(err)
			}
			if tool.Name == "commander_frontend_tools" {
				raw, err := json.Marshal(tool.InputSchema)
				if err != nil || json.Unmarshal(raw, &schema) != nil {
					t.Fatalf("schema: %s %v", raw, err)
				}
				found = true
			}
		}
		if !found || schema.Type != "object" || len(schema.Properties) != 0 || len(schema.Required) != 0 || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			t.Fatalf("%s schema: %+v", role, schema)
		}
		beforeInvalid := listCalls.Load()
		invalid, invalidErr := session.CallTool(ctx, &mcp.CallToolParams{Name: "commander_frontend_tools", Arguments: map[string]any{"extra": true}})
		if invalidErr == nil && (invalid == nil || !invalid.IsError) {
			t.Fatalf("%s MCP accepted an extra input: %+v", role, invalid)
		}
		if listCalls.Load() != beforeInvalid {
			t.Fatal("invalid MCP input reached the listing endpoint")
		}
		got, err := callMCP(ctx, session, "commander_frontend_tools", struct{}{})
		if err != nil || string(got) != response {
			t.Fatalf("MCP: %s %v", got, err)
		}
		session.Close()
	}
	readyBefore := readyCalls.Load()
	listBefore := listCalls.Load()
	if _, ok := findCommand("frontend-tools"); !ok {
		t.Fatal("command not registered")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	err = run([]string{"frontend-tools"})
	os.Stdout = old
	w.Close()
	out, readErr := io.ReadAll(r)
	r.Close()
	var expected bytes.Buffer
	if err := json.Indent(&expected, []byte(response), "", "  "); err != nil {
		t.Fatal(err)
	}
	expected.WriteByte('\n')
	if err != nil || readErr != nil || !bytes.Equal(out, expected.Bytes()) {
		t.Fatalf("CLI: %s (%v, %v)", out, err, readErr)
	}
	if readyCalls.Load() != readyBefore || listCalls.Load() != listBefore+1 {
		t.Fatalf("CLI made unexpected calls: ready %d list %d", readyCalls.Load()-readyBefore, listCalls.Load()-listBefore)
	}
	for _, args := range [][]string{{"frontend-tools", "extra"}, {"frontend-tools", "--help"}} {
		if err := run(args); err == nil || err.Error() != "usage: agentctl frontend-tools" {
			t.Fatalf("unexpected error for %v: %v", args, err)
		}
	}
	for _, value := range []string{"", "../sibling"} {
		t.Setenv("AGENT_COMMANDER_WORKER_ID", value)
		if err := run([]string{"frontend-tools"}); err == nil {
			t.Fatalf("accepted worker %q", value)
		}
	}
	if listCalls.Load() != listBefore+1 {
		t.Fatal("invalid command reached service")
	}
}
