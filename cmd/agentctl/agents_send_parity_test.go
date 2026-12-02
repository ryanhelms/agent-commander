package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// This runs in the default suite and inspects the actual managed MCP server,
// independently of the opt-in service integration test.
func TestSendCLIImplementsAdvertisedMCPFields(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_SOCKET="+os.DevNull,
		"AGENT_COMMANDER_WORKER_ID=w-catalog", "AGENT_COMMANDER_RUN_ID=r-catalog", "AGENT_COMMANDER_TOKEN=catalog", "AGENT_COMMANDER_ROLE=worker")
	client := mcp.NewClient(&mcp.Implementation{Name: "send-parity", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	found := false
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name != "commander_send" {
			continue
		}
		found = true
		data, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
	}
	if !found {
		t.Fatal("managed MCP server did not advertise commander_send")
	}
	command, ok := findCommand("send")
	if !ok || command.call == nil {
		t.Fatal("send CLI handler is not registered")
	}
	// Values vary independently, so accepting an option without forwarding it
	// or swapping worker and text cannot satisfy the comparison.
	type binding struct {
		required bool
		args     []string
		field    string
		value    string
	}
	bindings := map[string]binding{
		"worker_id":       {true, []string{"send", "w-target", "text"}, "path", "/v1/workers/w-target/messages"},
		"text":            {true, []string{"send", "w-1", "literal $HOME"}, "text", "literal $HOME"},
		"idempotency_key": {false, []string{"send", "--idempotency-key", "key-1", "w-1", "text"}, "idempotency_key", "key-1"},
	}
	for name, raw := range schema.Properties {
		binding, ok := bindings[name]
		if !ok {
			t.Errorf("MCP send field %q has no CLI binding", name)
			continue
		}
		var property struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &property) != nil || property.Type != "string" {
			t.Errorf("MCP send field %q is not a string: %s", name, raw)
		}
		if slices.Contains(schema.Required, name) != binding.required {
			t.Errorf("MCP send field %q requiredness differs from CLI", name)
		}
		call, err := command.call(binding.args)
		if err != nil {
			t.Errorf("CLI rejected MCP send field %q: %v", name, err)
			continue
		}
		input, ok := call.input.(map[string]string)
		if !ok || call.method != "POST" {
			t.Errorf("CLI returned invalid request for %q: %#v", name, call)
			continue
		}
		got := input[binding.field]
		if binding.field == "path" {
			got = call.path
		}
		if got != binding.value {
			t.Errorf("CLI field %q forwarded %q, want %q", name, got, binding.value)
		}
	}
	for name := range bindings {
		if _, ok := schema.Properties[name]; !ok {
			t.Errorf("MCP send field %q is missing", name)
		}
	}
	for _, args := range [][]string{{"send"}, {"send", "w-1"}} {
		if _, err := command.call(args); err == nil {
			t.Errorf("CLI accepted missing required fields: %q", args)
		}
	}
	if _, err := command.call([]string{"send", "w-1", "text"}); err != nil {
		t.Errorf("CLI requires optional idempotency key: %v", err)
	}
	var keySchema jsonschema.Schema
	if err := json.Unmarshal(schema.Properties["idempotency_key"], &keySchema); err != nil {
		t.Fatal(err)
	}
	keyValidator, err := keySchema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", "  "} {
		if err := keyValidator.Validate(key); err != nil {
			t.Fatalf("MCP schema rejects key %q: %v", key, err)
		}
		call, err := command.call([]string{"send", "--idempotency-key", key, "w-1", "text"})
		input, ok := call.input.(map[string]string)
		if err != nil || !ok || input["idempotency_key"] != key {
			t.Errorf("CLI did not preserve schema-accepted key %q: %#v (%v)", key, call, err)
		}
	}
	if _, err := command.call([]string{"send", "--idempotency-key"}); err == nil {
		t.Fatal("CLI accepted a flag with no key value")
	}
}
