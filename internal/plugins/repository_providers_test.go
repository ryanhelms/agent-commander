package plugins

import (
	"encoding/json"
	"testing"

	pluginapi "agentcommander/plugin-api"
)

func TestRepositoryProviderResolverBinding(t *testing.T) {
	provider := pluginapi.Contribution{Point: RepositoryProviderPoint, Owner: "acme.scm", OwnerVersion: "1.0.0", Value: json.RawMessage(
		`{"contract_version":1,"id":"acme.scm","name":"SCM","capabilities":["resolve_identity"],"tools":{"resolve_identity":{"id":"acme.scm.resolve","version":2}}}`)}
	tool := func(owner, id string, version int, action pluginapi.ToolAction) pluginapi.Contribution {
		raw, err := json.Marshal(pluginapi.Tool{ID: id, Version: version, Action: action, MCPTool: "resolve"})
		if err != nil {
			t.Fatal(err)
		}
		return pluginapi.Contribution{Point: "tools", Owner: owner, OwnerVersion: "1.0.0", Value: raw}
	}
	read := tool("acme.scm", "acme.scm.resolve", 2, pluginapi.ToolActionRead)
	oldVersion := read
	oldVersion.OwnerVersion = "0.9.0"
	wrongSystem := read
	wrongSystem.System = true
	cases := []struct {
		name  string
		tools []pluginapi.Contribution
		valid bool
	}{
		{name: "same owner and version", tools: []pluginapi.Contribution{read}, valid: true},
		{name: "missing tool"},
		{name: "foreign owner", tools: []pluginapi.Contribution{tool("other.scm", "acme.scm.resolve", 2, pluginapi.ToolActionRead)}},
		{name: "wrong action", tools: []pluginapi.Contribution{tool("acme.scm", "acme.scm.resolve", 2, pluginapi.ToolActionWrite)}},
		{name: "wrong version", tools: []pluginapi.Contribution{tool("acme.scm", "acme.scm.resolve", 1, pluginapi.ToolActionRead)}},
		{name: "different owner version", tools: []pluginapi.Contribution{oldVersion}},
		{name: "different system identity", tools: []pluginapi.Contribution{wrongSystem}},
		{name: "mixed owner generations", tools: []pluginapi.Contribution{read, oldVersion}},
		{name: "duplicate binding", tools: []pluginapi.Contribution{read, read}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := pluginapi.ContributionSnapshot{Contributions: append([]pluginapi.Contribution{provider}, tc.tools...)}
			providers, problems := RepositoryProviders(snapshot)
			if tc.valid {
				if len(providers) != 1 || providers[0].Entry.Tools == nil || len(problems) != 0 {
					t.Fatalf("expected a bound resolver, got %+v, problems %v", providers, problems)
				}
			} else if len(providers) != 0 || len(problems["acme.scm"]) != 1 {
				t.Fatalf("expected refusal, got %+v, problems %v", providers, problems)
			}
		})
	}
}

func TestRepositoryProviderWithoutResolverStaysDiscoverable(t *testing.T) {
	snapshot := pluginapi.ContributionSnapshot{Contributions: []pluginapi.Contribution{{Point: RepositoryProviderPoint, Owner: "acme.scm", Value: json.RawMessage(
		`{"contract_version":1,"id":"acme.scm","name":"SCM","capabilities":["resolve_identity"]}`)}}}
	providers, problems := RepositoryProviders(snapshot)
	if len(providers) != 1 || providers[0].Entry.Tools != nil || len(problems) != 0 {
		t.Fatalf("expected discovery without resolver, got %+v, problems %v", providers, problems)
	}
}
