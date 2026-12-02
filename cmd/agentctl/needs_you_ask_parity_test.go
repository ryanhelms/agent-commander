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

// Check the real managed MCP catalog against the CLI registration in the
// default suite, without requiring a running Commander service.
func TestAskCLIImplementsAdvertisedMCPFields(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_SOCKET="+os.DevNull,
		"AGENT_COMMANDER_WORKER_ID=w-catalog", "AGENT_COMMANDER_RUN_ID=r-catalog", "AGENT_COMMANDER_TOKEN=catalog", "AGENT_COMMANDER_ROLE=worker")
	client := mcp.NewClient(&mcp.Implementation{Name: "ask-parity", Version: "1"}, nil)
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
		if tool.Name != "commander_ask" {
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
		t.Fatal("managed MCP server did not advertise commander_ask")
	}
	command, ok := findCommand("ask")
	if !ok || command.call == nil {
		t.Fatal("ask CLI handler is not registered")
	}
	t.Setenv("AGENT_COMMANDER_WORKER_ID", "w-bound")
	type binding struct {
		required bool
		args     []string
		value    string
	}
	bindings := map[string]binding{
		"question":        {true, []string{"ask", "literal $HOME", "and `quotes`"}, "literal $HOME and `quotes`"},
		"idempotency_key": {false, []string{"ask", "--idempotency-key", "retry-key", "question"}, "retry-key"},
	}
	for name, raw := range schema.Properties {
		binding, ok := bindings[name]
		if !ok {
			t.Errorf("MCP ask field %q has no CLI binding", name)
			continue
		}
		var property struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &property) != nil || property.Type != "string" || slices.Contains(schema.Required, name) != binding.required {
			t.Errorf("MCP ask field %q type or requiredness differs from CLI", name)
		}
		call, err := command.call(binding.args)
		input, ok := call.input.(map[string]string)
		if err != nil || !ok || call.method != "POST" || call.path != "/v1/workers/w-bound/questions" || input[name] != binding.value {
			t.Errorf("CLI did not forward MCP field %q: %#v (%v)", name, call, err)
		}
	}
	for name := range bindings {
		if _, ok := schema.Properties[name]; !ok {
			t.Errorf("MCP ask field %q is missing", name)
		}
	}
	for _, args := range [][]string{{"ask"}, {"ask", "--idempotency-key"}, {"ask", "--idempotency-key", "key"}, {"ask", "--unknown", "q"}, {"ask", "--"}} {
		if _, err := command.call(args); err == nil {
			t.Errorf("accepted invalid ask arguments %q", args)
		}
	}
	call, err := command.call([]string{"ask", "--", "--literal"})
	input, ok := call.input.(map[string]string)
	if err != nil || !ok || input["question"] != "--literal" || input["idempotency_key"] != "" {
		t.Errorf("optional key or literal flag text was mishandled: %#v (%v)", call, err)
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
		call, err := command.call([]string{"ask", "--idempotency-key", key, "question"})
		input, ok := call.input.(map[string]string)
		if err != nil || !ok || input["idempotency_key"] != key {
			t.Errorf("CLI did not preserve schema-accepted key %q: %#v (%v)", key, call, err)
		}
	}
	for _, worker := range []string{"", "../other"} {
		t.Setenv("AGENT_COMMANDER_WORKER_ID", worker)
		if _, err := command.call([]string{"ask", "question"}); err == nil {
			t.Errorf("accepted invalid managed worker ID %q", worker)
		}
	}
}
