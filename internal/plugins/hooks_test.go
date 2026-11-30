package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentcommander/internal/toolregistry"
	pluginapi "agentcommander/plugin-api"
)

func guardManifest(mutate func(map[string]any)) map[string]any {
	m := map[string]any{
		"schema": 2, "id": "acme.guard", "version": "1.0.0", "api": "1", "name": "Guard",
		"runtime":      map[string]any{"command": []string{"bin/server"}},
		"capabilities": map[string]any{"veto": []string{"commit"}, "observe": []string{"run.start"}},
		"contributes": map[string]any{
			"hooks.operations": []any{
				map[string]any{"id": "acme.guard.commits", "operation": "commit", "mode": "veto"},
				map[string]any{"id": "acme.guard.runs", "operation": "run.start", "mode": "observe"},
			},
		},
	}
	if mutate != nil {
		mutate(m)
	}
	return m
}

func parseGuard(t *testing.T, mutate func(map[string]any)) (pluginapi.ManifestV2, error) {
	t.Helper()
	raw, err := json.Marshal(guardManifest(mutate))
	if err != nil {
		t.Fatal(err)
	}
	return ParseManifest(raw)
}

// A hook needs a runtime, its plugin's namespace and a capability for its
// operation in its mode; the capabilities are consent items.
func TestHookEntriesNeedTheirCapability(t *testing.T) {
	m, err := parseGuard(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := ManifestConsent(m)
	for _, want := range []ConsentItem{{Kind: ConsentVeto, Value: "commit"}, {Kind: ConsentObserve, Value: "run.start"}} {
		if !slices.Contains(items, want) {
			t.Errorf("consent %v lacks %v", items, want)
		}
	}
	for name, tc := range map[string]struct {
		mutate func(map[string]any)
		want   string
	}{
		"veto without capability": {func(m map[string]any) {
			m["capabilities"] = map[string]any{"observe": []string{"run.start", "commit"}}
		}, `declare capabilities.veto "commit"`},
		"outside the namespace": {func(m map[string]any) {
			m["contributes"].(map[string]any)["hooks.operations"].([]any)[0].(map[string]any)["id"] = "other.guard.commits"
		}, "must be unique and start with the plugin id"},
		"no runtime": {func(m map[string]any) { delete(m, "runtime") }, "needs a runtime"},
		"plugin lifecycle": {func(m map[string]any) {
			m["contributes"].(map[string]any)["hooks.operations"].([]any)[0].(map[string]any)["operation"] = "plugin.disable"
		}, "invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseGuard(t, tc.mutate); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// Hooks lists only entries the person consented to, so an update that adds
// a veto waits for consent before it has any say.
func TestHooksFollowConsent(t *testing.T) {
	m, err := parseGuard(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	record := Record{ID: m.ID, Version: m.Version, Command: m.Runtime.Command, Capabilities: m.Capabilities, Contributes: m.Contributes}
	if hooks := record.Hooks(); len(hooks) != 2 {
		t.Fatalf("hooks %+v", hooks)
	}
	record.Consent = &Consent{Capabilities: []ConsentItem{{Kind: ConsentProcess}, {Kind: ConsentObserve, Value: "run.start"}}}
	hooks := record.Hooks()
	if len(hooks) != 1 || hooks[0].ID != "acme.guard.runs" {
		t.Fatalf("hooks without veto consent %+v", hooks)
	}
	if added := addedItems(record.Consented(), ManifestConsent(m)); !slices.Equal(added, []ConsentItem{{Kind: ConsentVeto, Value: "commit"}}) {
		t.Fatalf("update asks for %v", added)
	}
	if !record.needsProcess() {
		t.Fatal("a plugin with hooks needs its process")
	}
}

// A schema 2 write tool installs with its action recorded, binds as a write
// tool, and stays unavailable without consent to it. Schema 1 still accepts
// read tools only.
func TestWriteToolInstallsWithConsent(t *testing.T) {
	state := t.TempDir()
	t.Setenv(fixtureMode, "serve")
	pkg := fixturePackage(t, "acme.notes", nil)
	manifest := map[string]any{
		"schema": 2, "id": "acme.notes", "version": "1.0.0", "api": "1", "name": "Notes",
		"runtime": map[string]any{"command": []string{"bin/server"}, "env_allow": []string{fixtureMode}},
		"contributes": map[string]any{"tools": []any{
			map[string]any{"id": "acme.notes.echo", "version": 1, "action": "write", "mcp_tool": "echo", "description": "Echo, as a write."},
		}},
	}
	raw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(pkg, ManifestName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ManifestConsent(parsed), ConsentItem{Kind: ConsentWrite, Value: "acme.notes.echo"}) {
		t.Fatalf("consent %v lacks the write tool", ManifestConsent(parsed))
	}
	record, err := Install(context.Background(), state, pkg, InstallOptions{environ: fixtureEnv})
	if err != nil {
		t.Fatal(err)
	}
	if len(record.Tools) != 1 || record.Tools[0].Action != toolregistry.Write {
		t.Fatalf("installed tools %+v", record.Tools)
	}
	// An older build reads installed.json strictly, so this key makes it
	// refuse the file instead of binding the tool as a read tool.
	installed, err := os.ReadFile(filepath.Join(Root(state), installedName))
	if err != nil || !strings.Contains(string(installed), `"action": "write"`) {
		t.Fatalf("installed.json does not record the write action: %v\n%s", err, installed)
	}

	host := NewHost(state)
	t.Cleanup(host.Close)
	set, err := host.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Tools) != 1 || set.Tools[0].Descriptor.Action != toolregistry.Write {
		t.Fatalf("registry tools %+v", set.Tools)
	}
	handler, err := set.Tools[0].Bind(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handler(context.Background(), toolregistry.Scope{}, map[string]any{"text": "hi"}); err != nil {
		t.Fatalf("consented write tool: %v", err)
	}

	unconsented := set.Records[0]
	unconsented.Consent = &Consent{Capabilities: []ConsentItem{{Kind: ConsentProcess}}}
	tool := host.registryTool(unconsented, unconsented.Tools[0], nil, nil)
	handler, err = tool.Bind(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handler(context.Background(), toolregistry.Scope{}, nil); !errors.Is(err, toolregistry.ErrUnavailable) {
		t.Fatalf("unconsented write tool answered %v", err)
	}

	schema1 := Manifest{Schema: 1, ID: "acme.old", Version: "1", Name: "Old", Command: []string{"x"},
		Contributes: Contributions{Tools: []ToolContribution{{MCPTool: "echo", ID: "acme.old.echo", Version: 1, Action: toolregistry.Write}}}}
	if err := schema1.Validate(); err == nil {
		t.Fatal("schema 1 accepted a write tool")
	}
}

// The person's hook choices persist beside installed.json.
func TestSetHookDisabled(t *testing.T) {
	state := t.TempDir()
	if ids, err := DisabledHooks(state); err != nil || len(ids) != 0 {
		t.Fatalf("fresh state disables %v, %v", ids, err)
	}
	if _, err := SetHookDisabled(state, "acme.guard.b", true); err != nil {
		t.Fatal(err)
	}
	if _, err := SetHookDisabled(state, "acme.guard.a", true); err != nil {
		t.Fatal(err)
	}
	ids, err := SetHookDisabled(state, "acme.guard.b", false)
	if err != nil || !slices.Equal(ids, []string{"acme.guard.a"}) {
		t.Fatalf("disabled %v, %v", ids, err)
	}
	if ids, _ := DisabledHooks(state); !slices.Equal(ids, []string{"acme.guard.a"}) {
		t.Fatalf("read back %v", ids)
	}
	if _, err := SetHookDisabled(state, "../escape", true); err == nil {
		t.Fatal("accepted a path as a hook ID")
	}
}
