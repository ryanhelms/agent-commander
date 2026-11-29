package plugins

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const themeOnly = `{"schema":2,"id":"acme.paper","version":"1.0.0","api":"1","name":"Paper",
"capabilities":{"ui":["page"]},
"contributes":{"themes":[{"id":"acme.paper","title":"Paper","file":"themes/paper.json"}],"teams.workspace_tools":[{"place":"a"}]}}`

func packageWith(t *testing.T, manifest string, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, file := range append(files, ManifestName) {
		path := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		content := "{}"
		if file == ManifestName {
			content = manifest
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestThemeOnlyPluginInstallsWithoutAProcess(t *testing.T) {
	state := t.TempDir()
	record, err := Install(context.Background(), state, packageWith(t, themeOnly, "themes/paper.json"), InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(record.Command) != 0 || len(record.Tools) != 0 || record.API != "1" {
		t.Fatalf("record = %+v", record)
	}
	installed, err := List(state)
	if err != nil || len(installed) != 1 {
		t.Fatalf("list = %v, %v", installed, err)
	}
	got := installed[0]
	if len(got.Contributes.Themes) != 1 || len(got.Contributes.Extensions["teams.workspace_tools"]) != 1 || got.Capabilities == nil {
		t.Fatalf("contributions did not survive installed.json: %+v", got.Contributes)
	}
	host, err := Load(state)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if len(host.Tools()) != 0 || len(host.Problems) != 0 {
		t.Fatalf("tools %v, problems %v", host.Tools(), host.Problems)
	}
	if _, err := Remove(state, "acme.paper"); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaTwoRefusals(t *testing.T) {
	base := func(change func(map[string]any)) string {
		var m map[string]any
		if err := json.Unmarshal([]byte(themeOnly), &m); err != nil {
			t.Fatal(err)
		}
		change(m)
		raw, _ := json.Marshal(m)
		return string(raw)
	}
	points := func(point string, entry map[string]any) func(map[string]any) {
		return func(m map[string]any) { m["contributes"] = map[string]any{point: []any{entry}} }
	}
	for want, manifest := range map[string]string{
		"is not supported":          base(func(m map[string]any) { m["api"] = "2" }),
		"must start with":           base(points("themes", map[string]any{"id": "other.paper", "title": "P", "file": "themes/paper.json"})),
		"only system plugins":       base(points("pages", map[string]any{"id": "acme.paper.p", "title": "P", "kind": "native", "view": "HostsPage"})),
		"does not contribute":       base(points("nav.places", map[string]any{"id": "acme.paper.n", "title": "P", "page": "acme.paper.gone", "mark": map[string]any{"letter": "P"}})),
		"/properties/version":       base(func(m map[string]any) { m["version"] = "data" }),
		"not a file in the package": base(func(map[string]any) {}),
		"missing properties":        base(func(m map[string]any) { delete(m, "name") }),
		"only the read action": base(func(m map[string]any) {
			m["runtime"] = map[string]any{"command": []any{"node"}}
			points("tools", map[string]any{"id": "acme.paper.w", "version": 1, "action": "write", "mcp_tool": "w"})(m)
		}),
		"must stay inside": base(func(m map[string]any) { m["runtime"] = map[string]any{"command": []any{"a/../../b"}} }),
	} {
		_, err := Install(context.Background(), t.TempDir(), packageWith(t, manifest), InstallOptions{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error with %q, got %v", want, err)
		}
	}
}

func TestSchemaOneInstalledFileMigrates(t *testing.T) {
	state := t.TempDir()
	old := `{"schema":1,"plugins":[{"id":"acme.old","version":"1.0.0","name":"Old","command":["node"],"digest":"sha256:x",
"installed_at":"2026-01-02T03:04:05Z","tools":[{"id":"acme.old.get","version":2,"mcp_tool":"get","description":"Get","input_schema":{"type":"object"}}]}]}`
	if err := ensurePrivateDir(Root(state)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(Root(state), installedName)
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	records, err := List(state)
	if err != nil {
		t.Fatal(err)
	}
	r := records[0]
	if r.API != "1" || len(r.Contributes.Tools) != 1 || r.Contributes.Tools[0].Version != 2 {
		t.Fatalf("record = %+v", r)
	}
	// Reading changes nothing on disk; the next change writes schema 2.
	if raw, _ := os.ReadFile(path); string(raw) != old {
		t.Fatal("List rewrote installed.json")
	}
	if _, err := Install(context.Background(), state, packageWith(t, themeOnly, "themes/paper.json"), InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	var written installedFile
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &written) != nil || written.Schema != 2 || len(written.Plugins) != 2 {
		t.Fatalf("installed.json = %s, %v", raw, err)
	}
	if records, err = List(state); err != nil || len(records) != 2 || records[0].Contributes.Tools[0].ID != "acme.old.get" {
		t.Fatalf("after migration: %+v, %v", records, err)
	}
}
