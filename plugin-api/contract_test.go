// Package pluginapi_test checks the plugin contract: each schema against its
// example files, and each schema or catalog against the code it describes.
package pluginapi_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"agentcommander/internal/mcpbridge"
	"agentcommander/internal/plugins"
	"github.com/google/jsonschema-go/jsonschema"
)

const suffix = ".schema.json"

// definitionsOnly holds $defs and validates no document of its own.
const definitionsOnly = "common"

func read(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func decode[T any](t *testing.T, name string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(read(t, name), &value); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return value
}

func parse(name string) (*jsonschema.Schema, error) {
	raw, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	schema := new(jsonschema.Schema)
	if err := json.Unmarshal(raw, schema); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return schema, nil
}

// load resolves one schema. A $ref to another file is read from this directory.
func load(t *testing.T, name string) *jsonschema.Resolved {
	t.Helper()
	schema, err := parse(name + suffix)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(&jsonschema.ResolveOptions{
		BaseURI: schema.ID,
		Loader:  func(uri *url.URL) (*jsonschema.Schema, error) { return parse(path.Base(uri.Path)) },
	})
	if err != nil {
		t.Fatalf("resolve %s: %v", name, err)
	}
	return resolved
}

func schemaNames(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*" + suffix)
	if err != nil || len(files) == 0 {
		t.Fatalf("no schemas found: %v", err)
	}
	var names []string
	for _, file := range files {
		if name := strings.TrimSuffix(file, suffix); name != definitionsOnly {
			names = append(names, name)
		}
	}
	return names
}

func exampleFiles(t *testing.T, name, kind string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("examples", name, kind, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("schema %s needs at least one %s example", name, kind)
	}
	return files
}

func TestSchemasValidateTheirExamples(t *testing.T) {
	names := schemaNames(t)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			schema := load(t, name)
			for _, file := range exampleFiles(t, name, "valid") {
				if err := schema.Validate(decode[any](t, file)); err != nil {
					t.Errorf("%s should pass: %v", file, err)
				}
			}
			for _, file := range exampleFiles(t, name, "invalid") {
				if schema.Validate(decode[any](t, file)) == nil {
					t.Errorf("%s should be refused", file)
				}
			}
		})
	}
	directories, err := os.ReadDir("examples")
	if err != nil {
		t.Fatal(err)
	}
	for _, directory := range directories {
		if !slices.Contains(names, directory.Name()) {
			t.Errorf("examples/%s has no schema", directory.Name())
		}
	}
}

// The schema 1 JSON Schema and the host's Go validator must agree, and every
// schema 1 plugin must be expressible in schema 2.
func TestSchemaOneMatchesHostAndFitsSchemaTwo(t *testing.T) {
	two := load(t, "manifest-v2")
	valid := append(exampleFiles(t, "manifest-v1", "valid"), "../examples/plugins/hello/plugin.json")
	for _, file := range valid {
		if _, err := plugins.ParseManifest(read(t, file)); err != nil {
			t.Errorf("host refuses %s: %v", file, err)
		}
		if err := load(t, "manifest-v1").Validate(decode[any](t, file)); err != nil {
			t.Errorf("schema refuses %s: %v", file, err)
		}
		manifest := decode[map[string]any](t, file)
		runtime := map[string]any{"command": manifest["command"]}
		if env, ok := manifest["env_allow"]; ok {
			runtime["env_allow"] = env
		}
		delete(manifest, "command")
		delete(manifest, "env_allow")
		manifest["schema"], manifest["api"], manifest["runtime"] = float64(2), "1", runtime
		if err := two.Validate(manifest); err != nil {
			t.Errorf("%s is not expressible in schema 2: %v", file, err)
		}
	}
	for _, file := range exampleFiles(t, "manifest-v1", "invalid") {
		if _, err := plugins.ParseManifest(read(t, file)); err == nil {
			t.Errorf("host accepts %s, which the schema refuses", file)
		}
	}
}

func TestDesignDocumentManifestIsValid(t *testing.T) {
	doc := string(read(t, "../design/PLUGIN-PLATFORM.md"))
	block := regexp.MustCompile("(?s)## Manifest schema 2.*?```json\n(.*?)```").FindStringSubmatch(doc)
	if block == nil {
		t.Fatal("design/PLUGIN-PLATFORM.md has no schema 2 manifest block")
	}
	var manifest any
	if err := json.Unmarshal([]byte(block[1]), &manifest); err != nil {
		t.Fatal(err)
	}
	if err := load(t, "manifest").Validate(manifest); err != nil {
		t.Fatal(err)
	}
}

// Both built-in themes pass, and removing any one role from either is refused.
func TestThemeRolesMatchDesignTokens(t *testing.T) {
	schema := load(t, "theme-tokens")
	themes := decode[struct {
		Themes map[string]json.RawMessage `json:"themes"`
	}](t, "../design/system/tokens.json").Themes
	for _, id := range []string{"blackGlass", "console"} {
		var theme map[string]any
		if err := json.Unmarshal(themes[id], &theme); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(theme); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		for section, value := range theme {
			roles, ok := value.(map[string]any)
			if !ok {
				continue
			}
			for role, held := range maps.Clone(roles) {
				delete(roles, role)
				if schema.Validate(theme) == nil {
					t.Errorf("%s without %s.%s should be refused", id, section, role)
				}
				roles[role] = held
			}
		}
	}
}

func TestToolCatalogMatchesBridge(t *testing.T) {
	catalog := decode[any](t, "catalog/mcp-tools.json")
	if err := load(t, "mcp-tools").Validate(catalog); err != nil {
		t.Fatal(err)
	}
	tools := decode[struct {
		Tools []struct {
			Name  string   `json:"name"`
			Roles []string `json:"roles"`
		} `json:"tools"`
	}](t, "catalog/mcp-tools.json").Tools
	for _, role := range []string{"coordinator", "worker"} {
		var listed []string
		for _, tool := range tools {
			if slices.Contains(tool.Roles, role) {
				listed = append(listed, tool.Name)
			}
		}
		registered, err := mcpbridge.ToolNames(context.Background(), role)
		if err != nil {
			t.Fatal(err)
		}
		same(t, role+" tools", listed, registered)
	}
}

type trayVerb struct {
	Verb     string `json:"verb"`
	App      bool   `json:"app"`
	ReadOnly bool   `json:"read_only"`
}

func TestTrayVerbCatalogMatchesHelperAndApp(t *testing.T) {
	if err := load(t, "tray-verbs").Validate(decode[any](t, "catalog/tray-verbs.json")); err != nil {
		t.Fatal(err)
	}
	var all, app, readOnly []string
	for _, verb := range decode[struct {
		Verbs []trayVerb `json:"verbs"`
	}](t, "catalog/tray-verbs.json").Verbs {
		all = append(all, verb.Verb)
		if verb.App {
			app = append(app, verb.Verb)
		}
		if verb.ReadOnly {
			readOnly = append(readOnly, verb.Verb)
		}
	}
	served, servedReadOnly := helperVerbs(t)
	same(t, "verbs the helper serves", all, served)
	same(t, "read-only verbs", readOnly, servedReadOnly)
	same(t, "verbs the app sends", app, appVerbs(t))
}

// helperVerbs reads the verbs the device agent dispatches on: the cases of each
// `switch verb`, each `verb == "…"` comparison, and the readOnlyVerbs keys.
func helperVerbs(t *testing.T) (served, readOnly []string) {
	t.Helper()
	files, err := filepath.Glob("../multiplayer/internal/device/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no device agent sources: %v", err)
	}
	isVerb := func(e ast.Expr) bool {
		ident, ok := e.(*ast.Ident)
		return ok && ident.Name == "verb"
	}
	text := func(e ast.Expr) (string, bool) {
		literal, ok := e.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			return "", false
		}
		value, err := strconv.Unquote(literal.Value)
		return value, err == nil && value != ""
	}
	add := func(e ast.Expr) {
		if value, ok := text(e); ok {
			served = append(served, value)
		}
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		tree, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.SwitchStmt:
				if n.Tag != nil && isVerb(n.Tag) {
					for _, statement := range n.Body.List {
						for _, e := range statement.(*ast.CaseClause).List {
							add(e)
						}
					}
				}
			case *ast.BinaryExpr:
				if n.Op == token.EQL && isVerb(n.X) {
					add(n.Y)
				}
			case *ast.ValueSpec:
				if len(n.Names) == 1 && n.Names[0].Name == "readOnlyVerbs" {
					for _, element := range n.Values[0].(*ast.CompositeLit).Elts {
						if value, ok := text(element.(*ast.KeyValueExpr).Key); ok {
							readOnly = append(readOnly, value)
						}
					}
				}
			}
			return true
		})
	}
	slices.Sort(served)
	return slices.Compact(served), readOnly
}

// appVerbs reads the raw values of the app's hand-copied MultiplayerVerb enum.
// Plan item 0.4 generates that enum from the catalog and replaces this reader.
func appVerbs(t *testing.T) []string {
	t.Helper()
	source := string(read(t, "../Sources/AgentCommander/MultiplayerContract.swift"))
	_, body, found := strings.Cut(source, "enum MultiplayerVerb")
	body, _, ended := strings.Cut(body, "var arguments")
	if !found || !ended {
		t.Fatal("MultiplayerVerb not found")
	}
	var verbs []string
	entry := regexp.MustCompile(`^(\w+)(?: = "([a-z-]+)")?$`)
	for _, line := range strings.Split(body, "\n") {
		list, ok := strings.CutPrefix(strings.TrimSpace(line), "case ")
		if !ok {
			continue
		}
		for _, part := range strings.Split(list, ",") {
			match := entry.FindStringSubmatch(strings.TrimSpace(part))
			if match == nil {
				t.Fatalf("unreadable enum case %q", part)
			}
			verbs = append(verbs, cmp.Or(match[2], match[1]))
		}
	}
	return verbs
}

func same(t *testing.T, what string, catalog, code []string) {
	t.Helper()
	catalog, code = slices.Sorted(slices.Values(catalog)), slices.Sorted(slices.Values(code))
	for _, name := range catalog {
		if !slices.Contains(code, name) {
			t.Errorf("%s: the catalog lists %q, the code does not", what, name)
		}
	}
	for _, name := range code {
		if !slices.Contains(catalog, name) {
			t.Errorf("%s: the code has %q, the catalog does not", what, name)
		}
	}
	if len(catalog) != len(code) && !t.Failed() {
		t.Errorf("%s: catalog has %d entries, code has %d", what, len(catalog), len(code))
	}
}
