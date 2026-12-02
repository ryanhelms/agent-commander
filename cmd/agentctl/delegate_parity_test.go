package main

import (
	"encoding/json"
	"strings"
	"testing"

	"agentcommander/internal/mcpbridge"
)

// These are the known gaps on the branch before the delegation CLI change
// lands. New missing MCP fields must be added to the CLI rather than this list.
var legacyDelegateOptionGaps = map[string]bool{
	"client":          true,
	"host":            true,
	"kind":            true,
	"idempotency_key": true,
}

func TestDelegateCLIImplementsAdvertisedMCPFields(t *testing.T) {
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
		missing := map[string]bool{}
		for field := range schema.Properties {
			if field == "name" || field == "task" {
				continue
			}
			flag := "--" + strings.ReplaceAll(field, "_", "-")
			args := []string{"delegate", flag, "value", "r-1", "w-1", "reader", "task"}
			call, err := delegateCall(args)
			input, ok := call.input.(map[string]string)
			if err != nil || !ok || call.path != "/v1/runs/r-1/workers" ||
				input["parent_id"] != "w-1" || input["name"] != "reader" || input["task"] != "task" || input[field] != "value" {
				missing[field] = true
				if !legacyDelegateOptionGaps[field] {
					t.Errorf("CLI option %q did not forward MCP field %q: %#v (%v)", flag, field, call.input, err)
				}
			}
		}
		for field := range legacyDelegateOptionGaps {
			if !missing[field] {
				t.Errorf("delegation option gap %q is fixed; remove it from the baseline", field)
			}
		}
		return
	}
	t.Fatal("MCP delegation tool is missing")
}
