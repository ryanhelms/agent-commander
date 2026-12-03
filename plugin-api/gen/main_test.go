package main

import (
	"agentcommander/internal/agentsoperations/delegategen"

	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// This is the drift check: it runs in `make test` and in CI's `go test ./...`.
func TestGeneratedTypesAreCurrent(t *testing.T) {
	files, err := generate("../..")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range files {
		got, err := os.ReadFile(filepath.Join("../..", path))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s does not match the schemas and the registered tools; run `make generate` and commit it", path)
		}
	}
}

// fromSchemas are the outputs a schema change reaches.
var fromSchemas = []string{goFile, swiftFile}

func copyContract(t *testing.T) string {
	t.Helper()
	copyOfRepository := t.TempDir()
	if err := os.CopyFS(filepath.Join(copyOfRepository, "plugin-api"), os.DirFS("..")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join("../..", delegategen.Source))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(copyOfRepository, delegategen.Source)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	return copyOfRepository
}

// A tool registered in Go and not yet in the catalog becomes a catalog entry
// and a CommanderTool case, which is the drift TestGeneratedTypesAreCurrent
// reports. A tool the bridge dropped leaves both.
func TestRegisteredToolReachesCatalogAndSwift(t *testing.T) {
	repository := copyContract(t)
	registered, err := registeredTools(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	before, err := generateFor(repository, registered)
	if err != nil {
		t.Fatal(err)
	}
	const dropped = "commander_frontend_tools"
	changed := map[string][]string{"worker": registered["worker"]}
	for _, name := range registered["coordinator"] {
		if name != dropped {
			changed["coordinator"] = append(changed["coordinator"], name)
		}
	}
	changed["worker"] = slices.DeleteFunc(slices.Clone(changed["worker"]), func(name string) bool { return name == dropped })
	changed["coordinator"] = append(changed["coordinator"], "commander_new_worker_id")
	after, err := generateFor(repository, changed)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ path, text string }{
		{toolCatalog, `"name": "commander_new_worker_id"`},
		{toolCatalog, `"case": "newWorkerID"`},
		{enumFile, "    /// Coordinator only.\n    case newWorkerID = \"commander_new_worker_id\"\n}"},
	} {
		if bytes.Contains(before[want.path], []byte(want.text)) {
			t.Errorf("%s already has %s", want.path, want.text)
		}
		if !bytes.Contains(after[want.path], []byte(want.text)) {
			t.Errorf("%s lacks %s:\n%s", want.path, want.text, after[want.path])
		}
	}
	for _, path := range []string{toolCatalog, enumFile} {
		if !bytes.Contains(before[path], []byte(dropped)) || bytes.Contains(after[path], []byte(dropped)) {
			t.Errorf("%s should lose %s with the bridge", path, dropped)
		}
	}
	for _, path := range fromSchemas {
		if !bytes.Equal(before[path], after[path]) {
			t.Errorf("%s changed with the tools", path)
		}
	}
}

// Only the verbs marked `app` are cases; a listed tool keeps its case name.
func TestEnumsFollowTheCatalogs(t *testing.T) {
	swift, err := writeEnums(
		[]tool{{Name: "commander_import", Case: "import", Roles: roles}},
		[]verb{
			{Verb: "workspace-prs", Case: "workspacePRs", Doc: "Open pull requests.", App: true},
			{Verb: "status", Case: "status", App: true},
			{Verb: "groups", Case: "groups"},
		})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"enum CommanderTool: String, CaseIterable, Sendable {\n    case `import` = \"commander_import\"\n}",
		"enum MultiplayerVerb: String, Sendable, CaseIterable {\n    /// Open pull requests.\n    case workspacePRs = \"workspace-prs\"\n    case status\n}",
	} {
		if !strings.Contains(string(swift), want) {
			t.Errorf("missing %q in:\n%s", want, swift)
		}
	}
	if _, err := writeEnums([]tool{{Name: "commander_a_b", Case: "aB", Roles: roles}, {Name: "commander_a__b", Case: "aB", Roles: roles}}, nil); err == nil {
		t.Error("two tools with one case name should be refused")
	}
}

func TestChangedSchemaChangesOutput(t *testing.T) {
	copyOfRepository := copyContract(t)
	before, err := generate(copyOfRepository)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(copyOfRepository, "plugin-api", "tool.schema.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(raw, []byte(`"mcp_tool": {`), []byte(`"extra_field": {"type": "string"}, "mcp_tool": {`), 1)
	if bytes.Equal(changed, raw) {
		t.Fatal("tool.schema.json has no mcp_tool property to change")
	}
	if err := os.WriteFile(file, changed, 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := generate(copyOfRepository)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range fromSchemas {
		if bytes.Equal(before[path], after[path]) {
			t.Errorf("%s did not change with the schema", path)
		}
	}
}
