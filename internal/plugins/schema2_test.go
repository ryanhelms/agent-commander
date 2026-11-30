package plugins

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentcommander/internal/contributions"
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
		switch {
		case file == ManifestName:
			content = manifest
		case strings.HasPrefix(file, "themes/"):
			content = validTheme(t)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// validTheme is a token file with every role.
func validTheme(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "plugin-api", "examples", "theme-tokens", "valid", "black-glass.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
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
	byPoint, err := got.Contributions(state)
	if err != nil || len(byPoint["themes"]) != 1 {
		t.Fatalf("contributions = %v, %v", byPoint, err)
	}
	var theme struct {
		File   string `json:"file"`
		Tokens struct {
			Name  string            `json:"name"`
			Color map[string]string `json:"color"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(byPoint["themes"][0], &theme); err != nil || theme.File != "themes/paper.json" ||
		theme.Tokens.Name != "Black glass" || theme.Tokens.Color["live"] == "" {
		t.Fatalf("themes entry = %s, %v", byPoint["themes"][0], err)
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
		// Write tools install since item 6.4; a hook still needs its capability.
		"declare capabilities.veto": base(func(m map[string]any) {
			m["runtime"] = map[string]any{"command": []any{"node"}}
			points("hooks.operations", map[string]any{"id": "acme.paper.h", "operation": "commit", "mode": "veto"})(m)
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
	// The older file is kept for a return to an older build.
	backup := path + ".schema1.bak"
	if kept, err := os.ReadFile(backup); err != nil || string(kept) != old {
		t.Fatalf("backup = %s, %v", kept, err)
	}
	if info, err := os.Stat(backup); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("backup is not private: %v", err)
	}
	if _, err := Remove(state, "acme.paper"); err != nil {
		t.Fatal(err)
	}
	if kept, err := os.ReadFile(backup); err != nil || string(kept) != old {
		t.Fatalf("a later write changed the backup: %s, %v", kept, err)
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

func TestThemeMissingARoleIsRefusedWithTheRoleName(t *testing.T) {
	var tokens map[string]any
	if err := json.Unmarshal([]byte(validTheme(t)), &tokens); err != nil {
		t.Fatal(err)
	}
	delete(tokens["color"].(map[string]any), "live")
	delete(tokens["contrast"].(map[string]any), "strongBorder")
	delete(tokens["surface"].(map[string]any)["panelShadow"].(map[string]any), "radius")
	raw, _ := json.Marshal(tokens)
	src := packageWith(t, themeOnly, "themes/paper.json")
	if err := os.WriteFile(filepath.Join(src, "themes", "paper.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	_, err := Install(context.Background(), state, src, InstallOptions{})
	want := `theme "acme.paper" (themes/paper.json): the theme is missing the roles color.live, contrast.strongBorder, surface.panelShadow.radius`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %s", err, want)
	}
	if installed, _ := List(state); len(installed) != 0 {
		t.Fatalf("a refused theme was installed: %+v", installed)
	}
}

func TestAppearanceRefusals(t *testing.T) {
	var tokens any
	if err := json.Unmarshal([]byte(validTheme(t)), &tokens); err != nil {
		t.Fatal(err)
	}
	manifest := func(contributes map[string]any) string {
		raw, _ := json.Marshal(map[string]any{"schema": 2, "id": "acme.paper", "version": "1.0.0", "api": "1", "name": "Paper", "contributes": contributes})
		return string(raw)
	}
	for want, m := range map[string]string{
		"leave tokens out": manifest(map[string]any{"themes": []any{map[string]any{"id": "acme.paper", "title": "P", "file": "themes/paper.json", "tokens": tokens}}}),
		"(themes/t.json)":  manifest(map[string]any{"layouts": []any{map[string]any{"id": "acme.paper", "title": "P", "template_file": "themes/t.json", "density": "compact"}}}),
	} {
		_, err := Install(context.Background(), t.TempDir(), packageWith(t, m, "themes/paper.json", "themes/t.json"), InstallOptions{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error with %q, got %v", want, err)
		}
	}
	bad := packageWith(t, themeOnly, "themes/paper.json")
	if err := os.WriteFile(filepath.Join(bad, "themes", "paper.json"), []byte(`{"name":`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(context.Background(), t.TempDir(), bad, InstallOptions{}); err == nil || !strings.Contains(err.Error(), "not JSON") {
		t.Errorf("a broken token file: %v", err)
	}
	layout := manifest(map[string]any{"layouts": []any{map[string]any{"id": "acme.paper", "title": "P", "template": "needs-you-first", "density": "compact"}}})
	if _, err := Install(context.Background(), t.TempDir(), packageWith(t, layout), InstallOptions{}); err != nil {
		t.Errorf("a host-template layout: %v", err)
	}
}

// A token file that stops matching the token set after install, such as when
// a role is added, holds back only that theme; the plugin's other entries stay.
func TestStaleThemeHoldsBackOnlyItsEntry(t *testing.T) {
	manifest := `{"schema":2,"id":"acme.paper","version":"1.0.0","api":"1","name":"Paper",
"contributes":{"themes":[{"id":"acme.paper","title":"Paper","file":"themes/paper.json"}],
"layouts":[{"id":"acme.paper.compact","title":"Compact","template":"mode-rail","density":"compact"}]}}`
	state := t.TempDir()
	record, err := Install(context.Background(), state, packageWith(t, manifest, "themes/paper.json"), InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var tokens map[string]any
	_ = json.Unmarshal([]byte(validTheme(t)), &tokens)
	delete(tokens["color"].(map[string]any), "live")
	raw, _ := json.Marshal(tokens)
	if err := os.WriteFile(filepath.Join(record.Dir(state), "themes", "paper.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	byPoint, err := record.Contributions(state)
	if err != nil {
		t.Fatal(err)
	}
	registry := contributions.New()
	if _, err := registry.Put(contributions.Owner{ID: record.ID, Version: record.Version}, byPoint); err != nil {
		t.Fatal(err)
	}
	problems := registry.Problems(record.ID)
	if len(problems) != 1 || problems[0].Point != "themes" || !strings.Contains(problems[0].Reason, "live") {
		t.Fatalf("problems = %+v", problems)
	}
	if s := registry.Snapshot(); len(s.Contributions) != 1 || s.Contributions[0].Point != "layouts" {
		t.Fatalf("snapshot = %+v", s)
	}
}
