package service

import (
	"encoding/json"
	"testing"

	"agentcommander/internal/contributions"
	"agentcommander/internal/plugins"
)

func TestRepositoryProviderContributions(t *testing.T) {
	registry := contributions.New()
	if err := registerRepositoryPoints(registry); err != nil {
		t.Fatal(err)
	}
	owner := contributions.Owner{ID: "example.gitlab", Version: "1.0.0"}
	entries := []json.RawMessage{
		json.RawMessage(`{"contract_version":1,"id":"example.gitlab","name":"GitLab","capabilities":["resolve_identity","read_metadata"]}`),
		json.RawMessage(`{"contract_version":1,"id":"example.gitlab.invalid","name":"Invalid","capabilities":["read_metadata"]}`),
		json.RawMessage(`{"contract_version":1,"id":"other.provider","name":"Foreign","capabilities":["resolve_identity"]}`),
	}
	if _, err := registry.Put(owner, map[string][]json.RawMessage{plugins.RepositoryProviderPoint: entries}); err != nil {
		t.Fatal(err)
	}
	if problems := registry.Problems(owner.ID); len(problems) != 1 {
		t.Fatalf("want one schema refusal, got %v", problems)
	}
	providers, problems := plugins.RepositoryProviders(registry.Snapshot())
	if len(providers) != 1 || providers[0].Owner != owner.ID || providers[0].Entry.ID != owner.ID ||
		providers[0].Entry.ContractVersion != 1 || len(providers[0].Entry.Capabilities) != 2 {
		t.Fatalf("unexpected providers: %+v", providers)
	}
	if len(problems[owner.ID]) != 1 {
		t.Fatalf("want one namespace refusal, got %v", problems)
	}
	if _, removed := registry.Remove(owner.ID); !removed {
		t.Fatal("provider owner was not removed")
	}
	providers, problems = plugins.RepositoryProviders(registry.Snapshot())
	if len(providers) != 0 || len(problems) != 0 {
		t.Fatalf("removed provider remains: %+v, %v", providers, problems)
	}
}

func TestInstalledRepositoryProviderIsDiscovered(t *testing.T) {
	dir := t.TempDir()
	installManifest(t, dir, `{"schema":2,"id":"acme.gitlab","version":"1.0.0","api":"1","name":"GitLab",
"contributes":{"repositories.providers":[{"contract_version":1,"id":"acme.gitlab","name":"GitLab","capabilities":["resolve_identity","read_metadata"]}]}}`)
	routes := testPluginRoutes(t, dir)
	providers, problems := plugins.RepositoryProviders(routes.contributions.Snapshot())
	if len(problems) != 0 || len(providers) != 1 || providers[0].Owner != "acme.gitlab" || providers[0].Entry.ID != "acme.gitlab" {
		t.Fatalf("providers %+v, problems %v", providers, problems)
	}
}
