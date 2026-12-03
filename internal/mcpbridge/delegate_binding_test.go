package mcpbridge

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"agentcommander/internal/localapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Exercise the registered handler with every option advertised by the real
// MCP server. A new option must reach the service, not merely appear in its
// input schema. The run and parent come from the managed session binding.
func TestDelegateRegisteredToolForwardsAdvertisedOptions(t *testing.T) {
	descriptors, err := ToolDescriptors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	for _, descriptor := range descriptors {
		if descriptor.Name == "commander_delegate" {
			if err := json.Unmarshal(descriptor.InputSchema, &schema); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(schema.Properties) == 0 {
		t.Fatal("delegate tool is missing or has no input properties")
	}
	arguments := make(map[string]string, len(schema.Properties))
	for name, property := range schema.Properties {
		if property.Type != "string" {
			t.Fatalf("delegate field %q has unsupported test type %q", name, property.Type)
		}
		arguments[name] = "sample-" + name
	}
	// Keep the value valid if the schema starts advertising the existing enum.
	arguments["kind"] = "coding"
	want := make(map[string]string, len(arguments)+1)
	for name, value := range arguments {
		want[name] = value
	}
	want["parent_id"] = "parent-1"

	dir, err := os.MkdirTemp("/tmp", "ac-delegate-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "service.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan map[string]string, 3)
	httpServer := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/workers/parent-1/frontend-tools/ready" {
			_, _ = fmt.Fprint(w, `{}`)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/runs/run-1/workers" || r.Header.Get("Authorization") != "Bearer bound-token" {
			t.Errorf("unexpected service request: %s %s authorization=%q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode delegate input: %v", err)
		}
		requests <- payload
		if payload["task"] == "refuse" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `{"error":"denied"}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"id":"worker-1"}`)
	})}
	go func() { _ = httpServer.Serve(listener) }()
	t.Cleanup(func() { _ = httpServer.Close() })

	server, err := buildServer(t.Context(), localapi.New(socket, "bound-token"), map[string]string{
		"AGENT_COMMANDER_WORKER_ID": "parent-1", "AGENT_COMMANDER_RUN_ID": "run-1",
		"AGENT_COMMANDER_TOKEN": "bound-token", "AGENT_COMMANDER_ROLE": "worker",
		"COMMANDER_NETWORK_SOCKET": os.DevNull,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	serverSide, clientSide := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "binding-test", Version: "1"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "commander_delegate", Arguments: arguments})
	if err != nil || result.IsError {
		t.Fatalf("delegate call failed: %+v, %v", result, err)
	}
	got := <-requests
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("delegate forwarded %v, want %v", got, want)
	}
	result, err = client.CallTool(t.Context(), &mcp.CallToolParams{Name: "commander_delegate", Arguments: map[string]string{"name": "reader", "task": "review"}})
	if err != nil || result.IsError {
		t.Fatalf("delegate without options failed: %+v, %v", result, err)
	}
	got = <-requests
	want = map[string]string{"parent_id": "parent-1", "name": "reader", "task": "review", "client": "", "host": "", "kind": "", "idempotency_key": ""}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("delegate changed omitted option encoding: %v, want %v", got, want)
	}
	result, err = client.CallTool(t.Context(), &mcp.CallToolParams{Name: "commander_delegate", Arguments: map[string]string{"name": "reader", "task": "refuse"}})
	if err != nil || result == nil || !result.IsError {
		t.Fatalf("service refusal did not reach MCP caller: %+v, %v", result, err)
	}
	got = <-requests
	if got["parent_id"] != "parent-1" || got["task"] != "refuse" {
		t.Fatalf("refused request was sent with wrong binding: %v", got)
	}
	// The managed tool's parent is bound by the connection; an extra input
	// must never replace it, whether the MCP decoder rejects or ignores it.
	result, err = client.CallTool(t.Context(), &mcp.CallToolParams{Name: "commander_delegate", Arguments: map[string]string{"name": "reader", "task": "scope", "parent_id": "foreign"}})
	if err != nil || result == nil {
		t.Fatalf("parent override call failed unexpectedly: %+v, %v", result, err)
	}
	if !result.IsError {
		got = <-requests
		if got["parent_id"] != "parent-1" {
			t.Fatalf("tool input replaced the managed parent: %v", got)
		}
	}
}

func TestDelegateManagedBindingRequiresIdentity(t *testing.T) {
	for _, env := range []map[string]string{
		{"AGENT_COMMANDER_RUN_ID": "run", "AGENT_COMMANDER_TOKEN": "token"},
		{"AGENT_COMMANDER_WORKER_ID": "worker", "AGENT_COMMANDER_TOKEN": "token"},
		{"AGENT_COMMANDER_WORKER_ID": "worker", "AGENT_COMMANDER_RUN_ID": "run"},
		{"AGENT_COMMANDER_WORKER_ID": "../worker", "AGENT_COMMANDER_RUN_ID": "run", "AGENT_COMMANDER_TOKEN": "token"},
		{"AGENT_COMMANDER_WORKER_ID": "worker", "AGENT_COMMANDER_RUN_ID": "../run", "AGENT_COMMANDER_TOKEN": "token"},
		{"AGENT_COMMANDER_WORKER_ID": "worker", "AGENT_COMMANDER_RUN_ID": "/", "AGENT_COMMANDER_TOKEN": "token"},
	} {
		if _, err := buildServer(t.Context(), localapi.New(os.DevNull, "token"), env, nil); err == nil {
			t.Errorf("accepted incomplete or invalid managed binding: %v", env)
		}
	}
}
