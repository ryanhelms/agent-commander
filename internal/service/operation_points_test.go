package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentcommander/internal/contributions"
	"agentcommander/internal/plugins"
)

func TestOperationPointPublishesSystemAndThirdPartyContributions(t *testing.T) {
	entry, err := os.ReadFile("../../plugin-api/examples/operation-entry/valid/delegate.json")
	if err != nil {
		t.Fatal(err)
	}
	routes := testPluginRoutes(t, t.TempDir())
	registry := routes.contributions
	system := contributions.Owner{ID: "commander.agents", Version: "1.0.0", System: true}
	thirdParty := contributions.Owner{ID: "acme.example", Version: "1.0.0"}
	thirdPartyEntry := json.RawMessage(strings.Replace(string(entry), "commander.agents.delegate", "acme.example.delegate", 1))
	if _, err := registry.Put(system, map[string][]json.RawMessage{operationPoint: {entry}}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Put(thirdParty, map[string][]json.RawMessage{operationPoint: {thirdPartyEntry}}); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, contribution := range registry.Snapshot().Contributions {
		if contribution.Point == operationPoint {
			found[contribution.Owner] = true
		}
	}
	if !found[system.ID] || !found[thirdParty.ID] {
		t.Fatalf("expected system and third-party operations, got %v", found)
	}
	if problems := registry.Problems(thirdParty.ID); len(problems) != 0 {
		t.Fatalf("valid entry was held back: %+v", problems)
	}
}

func TestPluginReportIncludesOperationAndHarnessProblems(t *testing.T) {
	dir := t.TempDir()
	writeHarnessPlugins(t, dir, map[string][]string{
		"acme.demo":  {`{"id":"other.owner.agent","name":"Demo","acp":{"command":"bin/echo-acp"}}`},
		"acme.other": {`{"id":"different.owner.agent","name":"Other","acp":{"command":"bin/echo-acp"}}`},
		"acme.good":  {`{"id":"acme.good.agent","name":"Good","acp":{"command":"bin/echo-acp"}}`},
	})
	path := filepath.Join(plugins.Root(dir), "installed.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var installed struct {
		Schema  int              `json:"schema"`
		Plugins []plugins.Record `json:"plugins"`
	}
	if err := json.Unmarshal(raw, &installed); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("../../plugin-api/examples/operation-entry/valid/delegate.json")
	if err != nil {
		t.Fatal(err)
	}
	valid := strings.Replace(string(fixture), "commander.agents.delegate", "acme.demo.delegate", 1)
	invalid := strings.Replace(valid, "acme.demo.delegate", "acme.demo.invalid", 1)
	invalid = strings.Replace(invalid, `"result_schema": {"type": "object"}`, `"result_schema": {"type": "object", "$ref": "https://example.invalid/schema"}`, 1)
	for i := range installed.Plugins {
		if installed.Plugins[i].ID == "acme.demo" {
			installed.Plugins[i].Contributes.Extensions[plugins.OperationPoint] = []json.RawMessage{
				json.RawMessage(valid), json.RawMessage(valid), json.RawMessage(invalid),
			}
		}
	}
	raw, err = json.Marshal(installed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	handler, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/plugins", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("plugin report returned %d: %s", response.Code, response.Body)
	}
	var list PluginList
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	views := map[string]PluginView{}
	for _, view := range list.Plugins {
		views[view.ID] = view
	}
	for _, message := range []string{"harness id", "duplicate id", "result_schema"} {
		if !strings.Contains(views["acme.demo"].Problem, message) {
			t.Errorf("demo report does not include %q: %+v", message, views["acme.demo"])
		}
	}
	if views["acme.demo"].State != plugins.StateDegraded ||
		!strings.Contains(views["acme.other"].Problem, "harness id") ||
		strings.Contains(views["acme.other"].Problem, "operations.entries") ||
		views["acme.good"].Problem != "" {
		t.Fatalf("unexpected plugin reports: %+v", views)
	}
}

func TestInstalledPluginContributesOperation(t *testing.T) {
	entry, err := os.ReadFile("../../plugin-api/examples/operation-entry/valid/delegate.json")
	if err != nil {
		t.Fatal(err)
	}
	entry = []byte(strings.Replace(string(entry), "commander.agents.delegate", "acme.example.delegate", 1))
	dir := t.TempDir()
	installManifest(t, dir, fmt.Sprintf(`{"schema":2,"id":"acme.example","version":"1.0.0","api":"1","name":"Example","contributes":{"operations.entries":[%s]}}`, entry))
	registry := testPluginRoutes(t, dir).contributions
	operations, problems := plugins.Operations(registry.Snapshot())
	if len(problems) != 0 || !slices.ContainsFunc(operations, func(operation plugins.OperationContribution) bool {
		return operation.Owner == "acme.example" && operation.Entry.ID == "acme.example.delegate"
	}) {
		t.Fatalf("installed plugin operation: %+v, problems %+v", operations, problems)
	}
}

func TestOperationPointHoldsInvalidContributions(t *testing.T) {
	entry, err := os.ReadFile("../../plugin-api/examples/operation-entry/invalid/authority.json")
	if err != nil {
		t.Fatal(err)
	}
	registry := testPluginRoutes(t, t.TempDir()).contributions
	owner := contributions.Owner{ID: "acme.example", Version: "1.0.0"}
	if _, err := registry.Put(owner, map[string][]json.RawMessage{operationPoint: {entry}}); err != nil {
		t.Fatal(err)
	}
	for _, contribution := range registry.Snapshot().Contributions {
		if contribution.Point == operationPoint && contribution.Owner == owner.ID {
			t.Fatalf("invalid authority was published: %+v", contribution)
		}
	}
	problems := registry.Problems(owner.ID)
	if len(problems) != 1 || problems[0].Point != operationPoint || problems[0].Waiting {
		t.Fatalf("expected a schema error, got %+v", problems)
	}
}
