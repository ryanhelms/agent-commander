package service

import (
	"encoding/json"
	"slices"
	"testing"

	"agentcommander/internal/mcpbridge"
	"agentcommander/internal/plugins"
)

func TestAgentsContributesDelegationAndGit(t *testing.T) {
	routes := testPluginRoutes(t, t.TempDir())
	snapshot := routes.contributions.Snapshot()
	operations, problems := plugins.Operations(snapshot)
	if len(problems) != 0 {
		t.Fatalf("invalid operation contributions: %v", problems)
	}
	var found bool
	for _, operation := range operations {
		if operation.Owner == agentsPluginID && operation.Entry.ID == "commander.agents.delegate" && operation.Entry.Version == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("Agents delegation operation missing: %+v", operations)
	}
	vcs, problems := plugins.VCSIntegrations(snapshot)
	if len(problems) != 0 || len(vcs) != 1 || vcs[0].Entry.ID != gitIntegration.ID {
		t.Fatalf("Agents Git contribution changed: %+v; problems: %v", vcs, problems)
	}
}

// The managed MCP connection supplies the run and parent from its own binding.
// Every other delegation argument must be advertised by the MCP server.
func TestDelegationOperationMatchesManagedMCPSchema(t *testing.T) {
	var operation plugins.Operation
	if err := json.Unmarshal(delegateOperation, &operation); err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(operation.InputSchema, &contract); err != nil {
		t.Fatal(err)
	}
	descriptors, err := mcpbridge.ToolDescriptors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, descriptor := range descriptors {
		if descriptor.Name != "commander_delegate" {
			continue
		}
		var advertised struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		}
		if err := json.Unmarshal(descriptor.InputSchema, &advertised); err != nil {
			t.Fatal(err)
		}
		delete(contract.Properties, "run_id")
		delete(contract.Properties, "parent_id")
		if len(contract.Properties) != len(advertised.Properties) {
			t.Fatalf("contract and MCP delegation fields differ: %v, %v", contract.Properties, advertised.Properties)
		}
		for name, raw := range contract.Properties {
			mcpProperty, ok := advertised.Properties[name]
			if !ok {
				t.Errorf("MCP delegation is missing %q", name)
				continue
			}
			var expected, actual struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal(raw, &expected); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(mcpProperty, &actual); err != nil {
				t.Fatal(err)
			}
			if actual.Type != expected.Type {
				t.Errorf("MCP delegation field %q has type %q, want %q", name, actual.Type, expected.Type)
			}
		}
		if !slices.Equal(descriptor.Roles, []string{"coordinator", "worker"}) {
			t.Errorf("unexpected MCP delegation roles: %v", descriptor.Roles)
		}
		for _, name := range contract.Required {
			if name != "run_id" && !slices.Contains(advertised.Required, name) {
				t.Errorf("MCP delegation does not require %q", name)
			}
		}
		if len(advertised.Required) != len(contract.Required)-1 {
			t.Errorf("unexpected MCP required fields: %v", advertised.Required)
		}
		return
	}
	t.Fatal("MCP delegation tool is missing")
}
