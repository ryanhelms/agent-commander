package plugins

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentcommander/internal/contributions"
	pluginapi "agentcommander/plugin-api"
)

const deckManifest = `{"schema":2,"id":"acme.deck","version":"1.0.0","api":"1","name":"Deck",
"contributes":{"layouts":[
{"id":"acme.deck","title":"Deck","template_file":"layouts/deck.json","density":"compact"},
{"id":"acme.deck.rail","title":"Rail","template":"mode-rail","density":"comfortable"}]}}`

// deckPackage is a package whose one declarative layout has the given
// template file.
func deckPackage(t *testing.T, template string) string {
	t.Helper()
	dir := packageWith(t, deckManifest, "layouts/deck.json")
	if err := os.WriteFile(filepath.Join(dir, "layouts", "deck.json"), []byte(template), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A template is refused at install unless it arranges host parts so that every
// mode and every place stays reachable. Each refusal names the layout, its
// file and the rule.
func TestDeclarativeLayoutIsCheckedAtInstall(t *testing.T) {
	for _, c := range []struct{ name, template, want string }{
		{"the mode rail", `{"format":1,"columns":[{"parts":["mode-rail"]},{"parts":["mode-title","mode-places"]}]}`, ""},
		{"the rail at the trailing edge", `{"format":1,"columns":[{"parts":["mode-places","profile"]},{"parts":["mode-rail"]}]}`, ""},
		{"one list", `{"format":1,"columns":[{"parts":["brand","inbox","all-places","profile"]}],"folds_groups":true}`, ""},
		{"a rail beside every place", `{"format":1,"columns":[{"parts":["mode-rail"]},{"parts":["all-places"]}]}`, ""},

		{"no place list", `{"format":1,"columns":[{"parts":["mode-rail"]},{"parts":["brand","profile"]}]}`, "needs one place list"},
		{"a rail alone", `{"format":1,"columns":[{"parts":["mode-rail"]}]}`, "needs one list column"},
		{"two lists", `{"format":1,"columns":[{"parts":["all-places"]},{"parts":["brand"]}]}`, "needs one list column"},
		{"both place lists", `{"format":1,"columns":[{"parts":["mode-rail"]},{"parts":["mode-places","all-places"]}]}`, "needs one place list"},
		{"one mode with no rail", `{"format":1,"columns":[{"parts":["mode-places"]}]}`, "needs mode-rail to reach the others"},
		{"a mode title with no rail", `{"format":1,"columns":[{"parts":["mode-title","all-places"]}]}`, "needs mode-rail"},
		{"the rail in the list", `{"format":1,"columns":[{"parts":["mode-rail","all-places"]}]}`, "a column of its own"},
		{"a part in both columns", `{"format":1,"columns":[{"parts":["mode-rail"]},{"parts":["mode-rail"]}]}`, "names mode-rail twice"},
		{"folding one mode", `{"format":1,"columns":[{"parts":["mode-rail"]},{"parts":["mode-places"]}],"folds_groups":true}`, "folds_groups"},

		// What the schema refuses: anything but the host's parts.
		{"an unknown part", `{"format":1,"columns":[{"parts":["all-places","ticker"]}]}`, "layouts/deck.json"},
		{"text of its own", `{"format":1,"heading":"Mine","columns":[{"parts":["all-places"]}]}`, "layouts/deck.json"},
		{"a place list of its own", `{"format":1,"columns":[{"parts":["all-places"],"places":["settings"]}]}`, "layouts/deck.json"},
		{"three columns", `{"format":1,"columns":[{"parts":["mode-rail"]},{"parts":["mode-places"]},{"parts":["profile"]}]}`, "layouts/deck.json"},
		{"another format", `{"format":2,"columns":[{"parts":["all-places"]}]}`, "layouts/deck.json"},
		{"not an object", `["all-places"]`, "must be a JSON object"},
		{"not JSON", `{"format":`, "not JSON"},
		{"too large", `{"format":1,"columns":[{"parts":["all-places"]}]}` + strings.Repeat(" ", maxLayoutTemplate), "layouts/deck.json"},
	} {
		_, err := Install(context.Background(), t.TempDir(), deckPackage(t, c.template), InstallOptions{})
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), `"acme.deck"`)):
			t.Errorf("%s: want an error with %q, got %v", c.name, c.want, err)
		}
	}
}

// No arrangement that passes the checks can hide a mode, a place or Settings:
// it always holds the rail or the list of every place, and one place list.
// The host draws Settings and Needs you inside those parts.
func TestEveryAcceptedArrangementKeepsAWayToEveryPlace(t *testing.T) {
	parts := []pluginapi.LayoutArrangementColumnsParts{"mode-rail", "brand", "mode-title", "inbox", "mode-places", "all-places", "profile"}
	accepted := 0
	// Every way to give each part to the first column, the second or neither.
	var assign func(i int, first, second []pluginapi.LayoutArrangementColumnsParts)
	assign = func(i int, first, second []pluginapi.LayoutArrangementColumnsParts) {
		if i < len(parts) {
			assign(i+1, first, second)
			assign(i+1, append(first[:len(first):len(first)], parts[i]), second)
			assign(i+1, first, append(second[:len(second):len(second)], parts[i]))
			return
		}
		a := pluginapi.LayoutArrangement{Format: 1}
		for _, column := range [][]pluginapi.LayoutArrangementColumnsParts{first, second} {
			if len(column) > 0 {
				a.Columns = append(a.Columns, pluginapi.LayoutArrangementColumns{Parts: column})
			}
		}
		if checkArrangement(a) != nil {
			return
		}
		accepted++
		has := map[pluginapi.LayoutArrangementColumnsParts]bool{}
		for _, column := range a.Columns {
			for _, part := range column.Parts {
				has[part] = true
			}
		}
		if !has["mode-rail"] && !has["all-places"] {
			t.Errorf("%+v has no way to every mode", a)
		}
		if has["mode-places"] == has["all-places"] {
			t.Errorf("%+v has no single place list", a)
		}
	}
	assign(0, nil, nil)
	if accepted == 0 {
		t.Fatal("no arrangement was accepted")
	}
}

// The snapshot's layouts entry carries the template file's contents, as a
// themes entry carries its tokens, and a manifest may not supply them itself.
func TestDeclarativeLayoutIsPublishedWithItsArrangement(t *testing.T) {
	state := t.TempDir()
	template := `{
  "format": 1,
  "columns": [{"parts": ["mode-rail"]}, {"parts": ["inbox", "mode-places"]}]
}`
	record, err := Install(context.Background(), state, deckPackage(t, template), InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if record.Contributes.Layouts[0].Arrangement != nil {
		t.Fatal("installed.json keeps only the manifest entry")
	}
	byPoint, err := record.Contributions(state)
	if err != nil {
		t.Fatal(err)
	}
	registry := contributions.New()
	if _, err := registry.Put(contributions.Owner{ID: record.ID, Version: record.Version}, byPoint); err != nil {
		t.Fatal(err)
	}
	if problems := registry.Problems(record.ID); len(problems) != 0 {
		t.Fatalf("problems = %+v", problems)
	}
	entries := registry.Snapshot().Contributions
	if len(entries) != 2 {
		t.Fatalf("snapshot = %+v", entries)
	}
	want := `{"arrangement":{"format":1,"columns":[{"parts":["mode-rail"]},{"parts":["inbox","mode-places"]}]},"density":"compact","id":"acme.deck","template_file":"layouts/deck.json","title":"Deck"}`
	if string(entries[0].Value) != want {
		t.Fatalf("declarative entry = %s", entries[0].Value)
	}
	var rail map[string]string
	if err := json.Unmarshal(entries[1].Value, &rail); err != nil || rail["template"] != "mode-rail" || len(rail) != 4 {
		t.Fatalf("host-template entry = %s, %v", entries[1].Value, err)
	}

	// A file that stops matching the schema after install holds back only its own entry.
	if err := os.WriteFile(filepath.Join(record.Dir(state), "layouts", "deck.json"), []byte(`{"format":1,"columns":[{"parts":["ticker"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if byPoint, err = record.Contributions(state); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Put(contributions.Owner{ID: record.ID, Version: record.Version}, byPoint); err != nil {
		t.Fatal(err)
	}
	if problems := registry.Problems(record.ID); len(problems) != 1 || problems[0].Point != "layouts" || problems[0].Entry != 0 {
		t.Fatalf("problems = %+v", problems)
	}

	supplied := strings.Replace(deckManifest, `"density":"compact"`, `"density":"compact","arrangement":{"format":1,"columns":[{"parts":["all-places"]}]}`, 1)
	if _, err := Install(context.Background(), t.TempDir(), packageWith(t, supplied, "layouts/deck.json"), InstallOptions{}); err == nil ||
		!strings.Contains(err.Error(), "leave arrangement out") {
		t.Errorf("a manifest with an arrangement: %v", err)
	}
}

// A manifest holds at most 16 declarative layouts, so a plugin's templates add
// at most 64 KiB to the snapshot.
func TestDeclarativeLayoutsAreBounded(t *testing.T) {
	manifest := func(count int) string {
		var layouts []any
		for i := range count {
			layouts = append(layouts, map[string]any{"id": "acme.deck.l" + string(rune('a'+i)), "title": "Deck", "template_file": "layouts/deck.json", "density": "compact"})
		}
		raw, _ := json.Marshal(map[string]any{"schema": 2, "id": "acme.deck", "version": "1.0.0", "api": "1", "name": "Deck", "contributes": map[string]any{"layouts": layouts}})
		return string(raw)
	}
	install := func(count int) error {
		dir := packageWith(t, manifest(count), "layouts/deck.json")
		if err := os.WriteFile(filepath.Join(dir, "layouts", "deck.json"), []byte(`{"format":1,"columns":[{"parts":["all-places"]}]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Install(context.Background(), t.TempDir(), dir, InstallOptions{})
		return err
	}
	if err := install(maxDeclarativeLayouts); err != nil {
		t.Errorf("%d declarative layouts: %v", maxDeclarativeLayouts, err)
	}
	if err := install(maxDeclarativeLayouts + 1); err == nil || !strings.Contains(err.Error(), "at most 16") {
		t.Errorf("%d declarative layouts: %v", maxDeclarativeLayouts+1, err)
	}
}
