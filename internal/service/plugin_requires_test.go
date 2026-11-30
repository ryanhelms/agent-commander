package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentcommander/internal/plugins"
)

func installManifest(t *testing.T, dir, manifest string) {
	t.Helper()
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := plugins.Install(context.Background(), dir, src, plugins.InstallOptions{}); err != nil {
		t.Fatal(err)
	}
}

// The plan's acceptance check for item 6.12: plugin B contributes to plugin
// A's point; removing A disables B's entry and the Plugins page says so.
func TestRemovingAPointOwnerDisablesItsContributorsEntriesAndSaysSo(t *testing.T) {
	dir := t.TempDir()
	installManifest(t, dir, `{"schema":2,"id":"acme.auth","version":"1.2.0","api":"1","name":"Auth",
"extension_points":[{"id":"acme.auth.providers","version":1,"schema":{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}}]}`)
	installManifest(t, dir, `{"schema":2,"id":"acme.jira","version":"3.0.0","api":"1","name":"Jira",
"requires":{"plugins":{"acme.auth":"^1.0"}},
"contributes":{"acme.auth.providers":[{"id":"jira"}]}}`)
	host := plugins.NewHost(dir)
	t.Cleanup(host.Close)
	binding, err := newToolBinding(dir, ToolSource{Plugins: host})
	if err != nil {
		t.Fatal(err)
	}
	routes := newPluginRoutes(dir, binding, binding.refresh, nil)
	view := func() (published bool, jira PluginView) {
		t.Helper()
		routes.sync()
		for _, c := range routes.contributions.Snapshot().Contributions {
			published = published || (c.Point == "acme.auth.providers" && c.Owner == "acme.jira")
		}
		list, err := routes.snapshot()
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range list.Plugins {
			if p.ID == "acme.jira" {
				jira = p
			}
		}
		return published, jira
	}
	if published, jira := view(); !published || jira.Problem != "" || jira.State != plugins.StateEnabled {
		t.Fatalf("both enabled: published %v, %+v", published, jira)
	}
	if _, err := plugins.SetEnabled(dir, "acme.auth", false); err != nil {
		t.Fatal(err)
	}
	if published, jira := view(); published || jira.State != plugins.StateDegraded ||
		!strings.Contains(jira.Problem, "acme.auth.providers entry 0 is disabled: it needs plugin acme.auth, which is disabled") {
		t.Fatalf("A disabled: published %v, %+v", published, jira)
	}
	if _, err := plugins.SetEnabled(dir, "acme.auth", true); err != nil {
		t.Fatal(err)
	}
	if published, jira := view(); !published || jira.Problem != "" {
		t.Fatalf("A enabled again: published %v, %+v", published, jira)
	}
	if _, err := plugins.Remove(dir, "acme.auth"); err != nil {
		t.Fatal(err)
	}
	if published, jira := view(); published || jira.State != plugins.StateDegraded ||
		!strings.Contains(jira.Problem, "it needs plugin acme.auth, which is not installed") {
		t.Fatalf("A removed: published %v, %+v", published, jira)
	}
}

// A plugin that contributes to another third party's point without naming
// it in requires.plugins is refused with a reason.
func TestContributionToAnUnrequiredPluginsPointIsRefused(t *testing.T) {
	dir := t.TempDir()
	installManifest(t, dir, `{"schema":2,"id":"acme.auth","version":"1.2.0","api":"1","name":"Auth",
"extension_points":[{"id":"acme.auth.providers","version":1,"schema":{"type":"object"}}]}`)
	installManifest(t, dir, `{"schema":2,"id":"acme.rogue","version":"1.0.0","api":"1","name":"Rogue",
"contributes":{"acme.auth.providers":[{"id":"rogue"}]}}`)
	routes := testPluginRoutes(t, dir)
	list, err := routes.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list.Plugins {
		if p.ID == "acme.rogue" && !strings.Contains(p.Problem, "requires.plugins does not name") {
			t.Fatalf("rogue %+v", p)
		}
	}
	if s := thirdParty(routes.contributions.Snapshot()); len(s.Contributions) != 0 {
		t.Fatalf("published %+v", s.Contributions)
	}
}
