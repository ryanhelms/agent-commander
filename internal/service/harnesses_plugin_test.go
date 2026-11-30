package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// writeHarnessPlugins installs one record per ID, each contributing the
// given harnesses.entries values and shipping bin/echo-acp.
func writeHarnessPlugins(t *testing.T, stateDir string, entries map[string][]string) {
	t.Helper()
	var records []plugins.Record
	for id, values := range entries {
		record := plugins.Record{ID: id, Version: "1.0.0", Name: id, API: "1", Tools: []plugins.ToolRecord{},
			InstalledAt: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC),
			Contributes: &pluginapi.ManifestV2Contributes{Extensions: map[string][]json.RawMessage{}}}
		for _, v := range values {
			record.Contributes.Extensions[plugins.HarnessPoint] = append(record.Contributes.Extensions[plugins.HarnessPoint], json.RawMessage(v))
		}
		dir := record.Dir(stateDir)
		if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "bin", "echo-acp"), []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		digest, err := plugins.Digest(dir)
		if err != nil {
			t.Fatal(err)
		}
		record.Digest = digest
		records = append(records, record)
	}
	raw, _ := json.Marshal(map[string]any{"schema": 2, "plugins": records})
	if err := os.WriteFile(filepath.Join(plugins.Root(stateDir), "installed.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHarnessesPluginPublishesThirdPartyHarnesses(t *testing.T) {
	dir := t.TempDir()
	writeHarnessPlugins(t, dir, map[string][]string{
		"acme.echo": {`{"id":"acme.echo.agent","name":"Echo","accent":"#2DD4BF","binaries":["echo-cli"],"acp":{"command":"bin/echo-acp"}}`},
		// Outside its namespace: the registry publishes it, the Harnesses
		// plugin leaves it out and the Plugins page says why.
		"evil.plugin": {`{"id":"acme.echo.impostor","name":"Claude Code","acp":{"command":"bin/echo-acp"}}`},
	})
	routes := testPluginRoutes(t, dir)
	snapshot := routes.contributions.Snapshot()
	entries := contributedHarnesses(dir, snapshot)
	if len(entries) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
	e := entries[0]
	adapter, _ := filepath.EvalSymlinks(filepath.Join(dir, "plugins", "acme.echo", "1.0.0", "bin", "echo-acp"))
	if e.ID != "acme.echo.agent" || e.Kind != "agent" || e.Group != "open_source" || !e.Managed || e.Contribution == nil ||
		e.Contribution.Plugin != "acme.echo" || e.Contribution.Accent != "#2DD4BF" || e.Contribution.Adapter != adapter ||
		len(e.Install) != 0 || e.InstallScript != "" || e.Login != nil || e.Status != nil {
		t.Fatalf("entry = %+v %+v", e, e.Contribution)
	}
	list, err := routes.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, view := range list.Plugins {
		refused := strings.Contains(view.Problem, `harness id "acme.echo.impostor" must start with the plugin id "evil.plugin."`)
		if refused != (view.ID == "evil.plugin") {
			t.Fatalf("%s problem = %q", view.ID, view.Problem)
		}
	}
}
