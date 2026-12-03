package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"agentcommander/internal/agentsoperations"
	"agentcommander/internal/mcpbridge"
	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
	"github.com/google/jsonschema-go/jsonschema"
)

func TestProtectedDelegateDescriptorAndClients(t *testing.T) {
	legacy := sha256.Sum256(agentsoperations.DelegateDescriptor())
	if hex.EncodeToString(legacy[:]) != "a637367522152cdd0dd0eb8bdd457a73ad615448589277a01d7658b3e29b69ef" {
		t.Fatal("legacy v1 descriptor bytes changed")
	}
	raw := agentsoperations.ProtectedDelegateDescriptor()
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	schema, err := pluginapi.Schema("operation-entry")
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(doc); err != nil {
		t.Fatalf("invalid protected descriptor: %v", err)
	}
	var operation plugins.Operation
	if err := json.Unmarshal(raw, &operation); err != nil {
		t.Fatal(err)
	}
	if agentsoperations.ProtectedDelegateVersion != 2 {
		t.Fatal("wrong protected generated version")
	}
	if operation.ID != agentsoperations.DelegateID || operation.Version != agentsoperations.ProtectedDelegateVersion || operation.Authority.Action != "agent.delegate" || operation.Retry != "none" || operation.Progress != "none" {
		t.Fatalf("protected operation metadata: %+v", operation)
	}
	var input struct {
		Type                 string                     `json:"type"`
		AdditionalProperties bool                       `json:"additionalProperties"`
		Properties           map[string]json.RawMessage `json:"properties"`
		Required             []string                   `json:"required"`
	}
	if err := json.Unmarshal(operation.InputSchema, &input); err != nil {
		t.Fatal(err)
	}
	if input.Type != "object" || input.AdditionalProperties || !reflect.DeepEqual(input.Required, []string{"run_id", "name", "task"}) || len(input.Properties) != 8 {
		t.Fatalf("input schema: %s", operation.InputSchema)
	}
	var inputSchema jsonschema.Schema
	if err := json.Unmarshal(operation.InputSchema, &inputSchema); err != nil {
		t.Fatal(err)
	}
	resolved, err := inputSchema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []map[string]any{
		{"run_id": "r", "name": "n", "task": "t", "kind": "coding"},
		{"run_id": "r", "name": "n", "task": "t", "client": ""},
	} {
		if err := resolved.Validate(value); err != nil {
			t.Errorf("valid input rejected: %v", err)
		}
	}
	// JSON Schema intentionally does not assert the full runtime grammar: Go
	// whitespace trimming, UTF-8 byte limits, and API path-segment rules are
	// checked by the actual client binder before any request is sent.
	command, ok := findCommand(agentsoperations.ProtectedDelegateCLIName)
	if !ok || command.call == nil {
		t.Fatal("protected command missing")
	}
	longKey := strings.Repeat("é", 129)
	for _, tc := range []struct {
		name        string
		schemaValue map[string]any
		args        []string
	}{
		{"whitespace name", map[string]any{"run_id": "r", "name": "\u00a0", "task": "t"}, []string{"delegate-protected", "r", "p", "\u00a0", "t"}},
		{"whitespace task", map[string]any{"run_id": "r", "name": "n", "task": "\u00a0"}, []string{"delegate-protected", "r", "p", "n", "\u00a0"}},
		{"UTF-8 byte limit", map[string]any{"run_id": "r", "name": "n", "task": "t", "idempotency_key": longKey}, []string{"delegate-protected", "--idempotency-key", longKey, "r", "p", "n", "t"}},
		{"invalid run segment", map[string]any{"run_id": "/", "name": "n", "task": "t"}, []string{"delegate-protected", "/", "p", "n", "t"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := resolved.Validate(tc.schemaValue); err != nil {
				t.Fatalf("schema no longer overaccepts example: %v", err)
			}
			if _, err := command.call(tc.args); err == nil {
				t.Fatal("registered CLI accepted schema-valid value")
			}
		})
	}
	for _, field := range []string{"run_id", "name", "task", "idempotency_key"} {
		var property struct {
			Description string `json:"description"`
		}
		if err := json.Unmarshal(input.Properties[field], &property); err != nil || property.Description == "" {
			t.Errorf("constraint description missing for %s", field)
		}
	}
	for _, value := range []map[string]any{
		{"run_id": "r", "name": "n", "task": "t", "kind": "invalid"},
		{"run_id": "r", "name": "n", "task": "t", "client": nil},
		{"run_id": "r", "name": "n", "task": "t", "unknown": "x"},
		{"run_id": "r", "name": "", "task": "t"},
	} {
		if err := resolved.Validate(value); err == nil {
			t.Errorf("invalid input accepted: %v", value)
		}
	}
	tools, err := mcpbridge.ToolDescriptors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, tool := range tools {
		if tool.Name != agentsoperations.ProtectedDelegateMCPName {
			continue
		}
		found = true
		if !slices.Equal(tool.Roles, []string{"coordinator", "worker"}) {
			t.Fatalf("roles: %v", tool.Roles)
		}
		var advertised struct {
			Properties           map[string]json.RawMessage `json:"properties"`
			Required             []string                   `json:"required"`
			AdditionalProperties bool                       `json:"additionalProperties"`
		}
		if err := json.Unmarshal(tool.InputSchema, &advertised); err != nil {
			t.Fatal(err)
		}
		delete(input.Properties, "run_id")
		delete(input.Properties, "parent_id")
		if advertised.AdditionalProperties || !reflect.DeepEqual(advertised.Required, []string{"name", "task"}) || len(advertised.Properties) != len(input.Properties) {
			t.Fatalf("MCP schema differs: %s", tool.InputSchema)
		}
		for name, expected := range input.Properties {
			var a, b any
			if json.Unmarshal(expected, &a) != nil || json.Unmarshal(advertised.Properties[name], &b) != nil || !reflect.DeepEqual(a, b) {
				t.Errorf("field %s differs: %s vs %s", name, expected, advertised.Properties[name])
			}
		}
	}
	if !found {
		t.Fatal("protected MCP tool missing")
	}
	cmd, ok := findCommand(agentsoperations.ProtectedDelegateCLIName)
	if !ok || cmd.options == nil {
		t.Fatal("protected CLI missing")
	}
	options, err := cmd.options()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"client", "host", "kind", "idempotency_key"} {
		if !slices.ContainsFunc(options, func(option commandOption) bool {
			return option.Field == name && option.Name == strings.ReplaceAll(name, "_", "-") && option.Type == "string"
		}) {
			t.Errorf("missing CLI option %s", name)
		}
	}
	if len(options) != 4 {
		t.Fatalf("unexpected CLI options: %v", options)
	}
	for _, rawSchema := range []json.RawMessage{operation.ResultSchema, operation.ErrorSchema} {
		if !bytes.Equal(bytes.TrimSpace(rawSchema), []byte(`{"type":"object"}`)) {
			var v map[string]any
			if json.Unmarshal(rawSchema, &v) != nil || !reflect.DeepEqual(v, map[string]any{"type": "object"}) {
				t.Fatalf("unsupported claimed result: %s", rawSchema)
			}
		}
	}
}
