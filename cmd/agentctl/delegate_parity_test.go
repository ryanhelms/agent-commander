package main

import (
	"encoding/json"
	"strings"
	"testing"

	"agentcommander/internal/mcpbridge"
)

func TestDelegateCLIImplementsAdvertisedMCPFields(t *testing.T) {
	command, ok := findCommand("delegate")
	if !ok || command.call == nil {
		t.Fatal("delegate command is not registered")
	}
	descriptors, err := mcpbridge.ToolDescriptors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, descriptor := range descriptors {
		if descriptor.Name != "commander_delegate" {
			continue
		}
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(descriptor.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		for field := range schema.Properties {
			if field == "name" || field == "task" {
				continue
			}
			flag := "--" + strings.ReplaceAll(field, "_", "-")
			args := []string{"delegate", flag, "value", "r-1", "w-1", "reader", "task"}
			call, err := command.call(args)
			input, ok := call.input.(map[string]string)
			if err != nil || !ok || call.path != "/v1/runs/r-1/workers" ||
				input["parent_id"] != "w-1" || input["name"] != "reader" || input["task"] != "task" || input[field] != "value" {
				t.Errorf("CLI option %q did not forward MCP field %q: %#v (%v)", flag, field, call.input, err)
			}
		}
		return
	}
	t.Fatal("MCP delegation tool is missing")
}
