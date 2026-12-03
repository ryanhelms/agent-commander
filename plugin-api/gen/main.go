// Command gen writes the Go and Swift types of the plugin contract from its
// JSON Schemas, and the Swift tool and tray verb enums from its catalogs
// (catalog.go). Run it with `make generate`; TestGeneratedTypesAreCurrent fails
// when a committed file no longer matches the schemas or the registered tools.
//
// It reads the part of JSON Schema the contract uses: objects with properties,
// $ref to a file or a $def, string enums, arrays, maps and scalars. A shape it
// cannot name as one type (anyOf, oneOf, a free-form object) stays raw JSON.
// Conditions such as if/then and patterns are the validator's job, not a type's.
package main

import (
	"agentcommander/internal/agentsoperations/delegategen"

	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	goFile    = "plugin-api/contract_gen.go"
	swiftFile = "Sources/AgentCommander/PluginContract.generated.swift"
	notice    = "Code generated from plugin-api/*.schema.json by `make generate`. DO NOT EDIT."
)

// roots are the schemas that become types, in output order.
var roots = []struct{ file, name string }{
	{"manifest-v1", "ManifestV1"},
	{"manifest-v2", "ManifestV2"},
	{"nav-mode", "NavMode"},
	{"nav-group", "NavGroup"},
	{"nav-place", "NavPlace"},
	{"page", "Page"},
	{"theme", "Theme"},
	{"theme-tokens", "ThemeTokens"},
	{"layout", "Layout"},
	{"layout-arrangement", "LayoutArrangement"},
	{"command", "Command"},
	{"route", "Route"},
	{"event", "Event"},
	{"tool", "Tool"},
	{"state-section", "StateSection"},
	{"contribution", "Contribution"},
	{"contribution-snapshot", "ContributionSnapshot"},
	{"page-action", "PageAction"},
	{"page-tree-node", "PageTreeNode"},
	{"page-data", "PageData"},
	{"page-node", "PageNode"},
	{"page-tree", "PageTree"},
	{"page-request", "PageRequest"},
	{"page-render-result", "PageRenderResult"},
	{"page-command", "PageCommand"},
	{"page-data-update", "PageDataUpdate"},
	{"page-source", "PageSource"},
	{"page-view", "PageView"},
	{"harness-entry", "HarnessEntry"},
	{"route-request", "RouteRequest"},
	{"event-message", "EventMessage"},
	{"plugin-index", "PluginIndex"},
	{"notice", "Notice"},
	{"hook-entry", "HookEntry"},
	{"hook-check", "HookCheck"},
	{"hook-decision", "HookDecision"},
	{"hook-observation", "HookObservation"},
	{"task-integration", "TaskIntegration"},
	{"vcs-integration", "VCSIntegration"},
	{"agent-pack", "AgentPack"},
}

type node = map[string]any

type kind int

const (
	rawKind kind = iota
	stringKind
	intKind
	numberKind
	boolKind
	arrayKind
	mapKind
	structKind
	enumKind
)

type typ struct {
	kind kind
	name string // struct and enum
	elem *typ   // array and map
}

type field struct {
	key      string
	typ      typ
	required bool
}

// decl is one named type. A struct with extra also accepts other keys, each an
// array of raw values: the plugin-defined points of a manifest's contributes.
type decl struct {
	name, doc string
	fields    []field
	values    []string // enum
	extra     bool
}

type model struct {
	dir   string
	files map[string]node
	decls []*decl
	named map[string]bool
	// shared holds the enums a $ref names, by reference.
	shared map[string]typ
}

func (m *model) load(file string) (node, error) {
	if n, ok := m.files[file]; ok {
		return n, nil
	}
	raw, err := os.ReadFile(filepath.Join(m.dir, file))
	if err != nil {
		return nil, err
	}
	var n node
	if err := json.Unmarshal(raw, &n); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	m.files[file] = n
	return n, nil
}

func rootName(file string) (string, bool) {
	for _, r := range roots {
		if r.file+".schema.json" == file {
			return r.name, true
		}
	}
	return "", false
}

// typeOf maps one schema to a type. file is the schema file it came from and
// name is what a nested object or enum would be called.
func (m *model) typeOf(file, name string, n node) (typ, error) {
	if ref, ok := n["$ref"].(string); ok {
		target, pointer, _ := strings.Cut(ref, "#")
		if target == "" {
			target = file
		}
		if pointer == "" {
			if named, ok := rootName(target); ok {
				return typ{kind: structKind, name: named}, nil
			}
			return typ{}, fmt.Errorf("%s: $ref %q is not a generated schema", file, ref)
		}
		root, err := m.load(target)
		if err != nil {
			return typ{}, err
		}
		for _, step := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
			next, ok := root[step].(node)
			if !ok {
				return typ{}, fmt.Errorf("%s: $ref %q does not resolve", file, ref)
			}
			root = next
		}
		// A referenced object is a free-form schema, so only its scalars matter.
		if root["type"] == "object" {
			return typ{kind: rawKind}, nil
		}
		// A shared enum is one type, named after its definition.
		if _, ok := root["enum"]; ok {
			key := target + "#" + pointer
			if t, ok := m.shared[key]; ok {
				return t, nil
			}
			t, err := m.typeOf(target, goName(pointer[strings.LastIndex(pointer, "/")+1:]), root)
			if err == nil {
				m.shared[key] = t
			}
			return t, err
		}
		return m.typeOf(target, name, root)
	}
	// allOf narrows its first member, as schema 1 does for a read-only tool.
	if all, ok := n["allOf"].([]any); ok && n["type"] == nil && n["properties"] == nil {
		return m.typeOf(file, name, all[0].(node))
	}
	if values, ok := n["enum"].([]any); ok {
		d := &decl{name: name}
		for _, v := range values {
			s, ok := v.(string)
			if !ok {
				return typ{kind: rawKind}, nil
			}
			d.values = append(d.values, s)
		}
		return typ{kind: enumKind, name: name}, m.add(d)
	}
	switch c := n["const"].(type) {
	case string:
		return typ{kind: stringKind}, nil
	case float64:
		if c == float64(int(c)) {
			return typ{kind: intKind}, nil
		}
		return typ{kind: numberKind}, nil
	}
	switch n["type"] {
	case "string":
		return typ{kind: stringKind}, nil
	case "integer":
		return typ{kind: intKind}, nil
	case "number":
		return typ{kind: numberKind}, nil
	case "boolean":
		return typ{kind: boolKind}, nil
	case "array":
		items, _ := n["items"].(node)
		elem, err := m.typeOf(file, name, items)
		return typ{kind: arrayKind, elem: &elem}, err
	case "object":
		if _, ok := n["properties"].(node); ok {
			return typ{kind: structKind, name: name}, m.object(file, name, n)
		}
		if values, ok := n["additionalProperties"].(node); ok {
			elem, err := m.typeOf(file, name, values)
			return typ{kind: mapKind, elem: &elem}, err
		}
	}
	return typ{kind: rawKind}, nil
}

func (m *model) add(d *decl) error {
	if m.named[d.name] {
		return fmt.Errorf("two types are named %s", d.name)
	}
	m.named[d.name] = true
	m.decls = append(m.decls, d)
	return nil
}

func (m *model) object(file, name string, n node) error {
	d := &decl{name: name}
	d.doc, _ = n["description"].(string)
	if _, extra := n["additionalProperties"].(node); extra {
		d.extra = true
	}
	if err := m.add(d); err != nil {
		return err
	}
	var required []string
	list, _ := n["required"].([]any)
	for _, v := range list {
		required = append(required, v.(string))
	}
	properties := n["properties"].(node)
	keys := make([]string, 0, len(properties))
	for key := range properties {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		property, ok := properties[key].(node)
		if !ok {
			return fmt.Errorf("%s: property %q is not an object schema", file, key)
		}
		t, err := m.typeOf(file, name+goName(key), property)
		if err != nil {
			return err
		}
		d.fields = append(d.fields, field{key: key, typ: t, required: slices.Contains(required, key)})
	}
	return nil
}

func build(dir string) (*model, error) {
	m := &model{dir: dir, files: map[string]node{}, named: map[string]bool{}, shared: map[string]typ{}}
	for _, root := range roots {
		file := root.file + ".schema.json"
		n, err := m.load(file)
		if err != nil {
			return nil, err
		}
		if err := m.object(file, root.name, n); err != nil {
			return nil, err
		}
	}
	return m, nil
}

var initialisms = map[string]string{"api": "API", "id": "ID", "mcp": "MCP", "ui": "UI"}

func words(key string) []string {
	return strings.FieldsFunc(key, func(r rune) bool { return r == '_' || r == '-' || r == '.' })
}

func goName(key string) string {
	var b strings.Builder
	for _, word := range words(key) {
		if upper, ok := initialisms[word]; ok {
			b.WriteString(upper)
			continue
		}
		b.WriteString(strings.ToUpper(word[:1]) + word[1:])
	}
	return b.String()
}

// caseName is the lowerCamel name of a key, before any escaping.
func caseName(key string) string {
	parts := words(key)
	name := parts[0]
	for _, word := range parts[1:] {
		name += goName(word)
	}
	return name
}

var swiftKeywords = strings.Fields("as case class default enum extension false func import in init is nil operator private protocol public repeat return self static super switch throw true try where")

func swiftName(key string) string {
	name := caseName(key)
	if slices.Contains(swiftKeywords, name) {
		return "`" + name + "`"
	}
	return name
}

// ---- Go ---------------------------------------------------------------------

func goType(t typ) string {
	switch t.kind {
	case stringKind:
		return "string"
	case intKind:
		return "int"
	case numberKind:
		return "float64"
	case boolKind:
		return "bool"
	case arrayKind:
		return "[]" + goType(*t.elem)
	case mapKind:
		return "map[string]" + goType(*t.elem)
	case structKind, enumKind:
		return t.name
	}
	return "json.RawMessage"
}

func writeGo(m *model) ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "// %s\n\npackage pluginapi\n\nimport (\n\"encoding/json\"\n\"maps\"\n\"slices\"\n)\n", notice)
	for _, d := range m.decls {
		b.WriteString("\n")
		if d.values != nil {
			fmt.Fprintf(&b, "type %s string\n\nconst (\n", d.name)
			for _, v := range d.values {
				fmt.Fprintf(&b, "%s%s %s = %q\n", d.name, goName(v), d.name, v)
			}
			b.WriteString(")\n")
			continue
		}
		if d.doc != "" {
			fmt.Fprintf(&b, "// %s: %s\n", d.name, d.doc)
		}
		fmt.Fprintf(&b, "type %s struct {\n", d.name)
		for _, f := range d.fields {
			t, tag := goType(f.typ), f.key
			if !f.required {
				tag += ",omitempty"
				// A pointer keeps an absent value apart from zero.
				if f.typ.kind == structKind || f.typ.kind == intKind || f.typ.kind == numberKind {
					t = "*" + t
				}
			}
			fmt.Fprintf(&b, "%s %s `json:%q`\n", goName(f.key), t, tag)
		}
		if d.extra {
			b.WriteString("// Extensions holds the plugin-defined points, by point ID.\nExtensions map[string][]json.RawMessage `json:\"-\"`\n")
		}
		b.WriteString("}\n")
		if d.extra {
			writeGoExtra(&b, d)
		}
	}
	return format.Source(b.Bytes())
}

func writeGoExtra(b *bytes.Buffer, d *decl) {
	var keys []string
	for _, f := range d.fields {
		keys = append(keys, fmt.Sprintf("%q", f.key))
	}
	fmt.Fprintf(b, `
var %[2]sKeys = []string{%[3]s}

// UnmarshalJSON keeps every key the contract does not name in Extensions.
func (v *%[1]s) UnmarshalJSON(raw []byte) error {
type known %[1]s
var out known
if err := json.Unmarshal(raw, &out); err != nil {
return err
}
var all map[string]json.RawMessage
if err := json.Unmarshal(raw, &all); err != nil {
return err
}
for _, key := range slices.Sorted(maps.Keys(all)) {
if slices.Contains(%[2]sKeys, key) {
continue
}
var entries []json.RawMessage
if err := json.Unmarshal(all[key], &entries); err != nil {
return err
}
if out.Extensions == nil {
out.Extensions = map[string][]json.RawMessage{}
}
out.Extensions[key] = entries
}
*v = %[1]s(out)
return nil
}

// MarshalJSON writes Extensions back beside the named keys.
func (v %[1]s) MarshalJSON() ([]byte, error) {
type known %[1]s
raw, err := json.Marshal(known(v))
if err != nil || len(v.Extensions) == 0 {
return raw, err
}
all := map[string]any{}
if err := json.Unmarshal(raw, &all); err != nil {
return nil, err
}
for key, entries := range v.Extensions {
if !slices.Contains(%[2]sKeys, key) {
all[key] = entries
}
}
return json.Marshal(all)
}
`, d.name, strings.ToLower(d.name[:1])+d.name[1:], strings.Join(keys, ", "))
}

// ---- Swift ------------------------------------------------------------------

const prefix = "Contract"

func swiftType(t typ) string {
	switch t.kind {
	case stringKind:
		return "String"
	case intKind:
		return "Int"
	case numberKind:
		return "Double"
	case boolKind:
		return "Bool"
	case arrayKind:
		return "[" + swiftType(*t.elem) + "]"
	case mapKind:
		return "[String: " + swiftType(*t.elem) + "]"
	case structKind, enumKind:
		return prefix + t.name
	}
	return prefix + "JSON"
}

const swiftHead = `import Foundation

/// A value the contract leaves open.
enum ContractJSON: Codable, Equatable, Sendable {
    case null
    case bool(Bool)
    case number(Double)
    case string(String)
    case array([ContractJSON])
    case object([String: ContractJSON])

    init(from decoder: Decoder) throws {
        let value = try decoder.singleValueContainer()
        if value.decodeNil() {
            self = .null
        } else if let bool = try? value.decode(Bool.self) {
            self = .bool(bool)
        } else if let number = try? value.decode(Double.self) {
            self = .number(number)
        } else if let string = try? value.decode(String.self) {
            self = .string(string)
        } else if let array = try? value.decode([ContractJSON].self) {
            self = .array(array)
        } else {
            self = .object(try value.decode([String: ContractJSON].self))
        }
    }

    func encode(to encoder: Encoder) throws {
        var value = encoder.singleValueContainer()
        switch self {
        case .null: try value.encodeNil()
        case .bool(let bool): try value.encode(bool)
        case .number(let number): try value.encode(number)
        case .string(let string): try value.encode(string)
        case .array(let array): try value.encode(array)
        case .object(let object): try value.encode(object)
        }
    }
}

/// A key known only when the value is read.
struct ContractKey: CodingKey {
    let stringValue: String
    var intValue: Int? { nil }
    init(_ value: String) { stringValue = value }
    init?(stringValue: String) { self.stringValue = stringValue }
    init?(intValue: Int) { nil }
}
`

func writeSwift(m *model) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "// %s\n\n%s", notice, swiftHead)
	for _, d := range m.decls {
		b.WriteString("\n")
		if d.values != nil {
			fmt.Fprintf(&b, "enum %s%s: String, Codable, Equatable, Sendable, CaseIterable {\n", prefix, d.name)
			for _, v := range d.values {
				name := swiftName(v)
				if name == v {
					fmt.Fprintf(&b, "    case %s\n", name)
				} else {
					fmt.Fprintf(&b, "    case %s = %q\n", name, v)
				}
			}
			b.WriteString("}\n")
			continue
		}
		if d.doc != "" {
			fmt.Fprintf(&b, "/// %s\n", d.doc)
		}
		fmt.Fprintf(&b, "struct %s%s: Codable, Equatable, Sendable {\n", prefix, d.name)
		for _, f := range d.fields {
			optional := ""
			if !f.required {
				optional = "?"
			}
			fmt.Fprintf(&b, "    var %s: %s%s\n", swiftName(f.key), swiftType(f.typ), optional)
		}
		if d.extra {
			writeSwiftExtra(&b, d)
		} else if len(d.fields) > 0 {
			b.WriteString("\n    enum CodingKeys: String, CodingKey {\n")
			for _, f := range d.fields {
				name := swiftName(f.key)
				if strings.Trim(name, "`") == f.key {
					fmt.Fprintf(&b, "        case %s\n", name)
				} else {
					fmt.Fprintf(&b, "        case %s = %q\n", name, f.key)
				}
			}
			b.WriteString("    }\n")
		}
		b.WriteString("}\n")
	}
	return b.Bytes()
}

func writeSwiftExtra(b *bytes.Buffer, d *decl) {
	var keys []string
	for _, f := range d.fields {
		keys = append(keys, fmt.Sprintf("%q", f.key))
	}
	b.WriteString("    /// The plugin-defined points, by point ID.\n    var extensions: [String: [ContractJSON]] = [:]\n\n")
	fmt.Fprintf(b, "    private static let known: Set<String> = [%s]\n\n", strings.Join(keys, ", "))
	b.WriteString("    init(from decoder: Decoder) throws {\n        let values = try decoder.container(keyedBy: ContractKey.self)\n")
	for _, f := range d.fields {
		method := "decodeIfPresent"
		if f.required {
			method = "decode"
		}
		fmt.Fprintf(b, "        %s = try values.%s(%s.self, forKey: ContractKey(%q))\n", swiftName(f.key), method, swiftType(f.typ), f.key)
	}
	b.WriteString(`        for key in values.allKeys where !Self.known.contains(key.stringValue) {
            extensions[key.stringValue] = try values.decode([ContractJSON].self, forKey: key)
        }
    }

    func encode(to encoder: Encoder) throws {
        var values = encoder.container(keyedBy: ContractKey.self)
`)
	for _, f := range d.fields {
		method := "encodeIfPresent"
		if f.required {
			method = "encode"
		}
		fmt.Fprintf(b, "        try values.%s(%s, forKey: ContractKey(%q))\n", method, swiftName(f.key), f.key)
	}
	b.WriteString(`        for (key, entries) in extensions where !Self.known.contains(key) {
            try values.encode(entries, forKey: ContractKey(key))
        }
    }
`)
}

// generate returns each output file's content, by path from the repository
// root, for the tools the bridge registers now.
func generate(repository string) (map[string][]byte, error) {
	registered, err := registeredTools(context.Background())
	if err != nil {
		return nil, err
	}
	return generateFor(repository, registered)
}

// generateFor is generate for a given set of registered tool names, by role.
func generateFor(repository string, registered map[string][]string) (map[string][]byte, error) {
	m, err := build(filepath.Join(repository, "plugin-api"))
	if err != nil {
		return nil, err
	}
	golang, err := writeGo(m)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{goFile: golang, swiftFile: writeSwift(m)}
	if err := catalogs(repository, registered, files); err != nil {
		return nil, err
	}
	if err := delegategen.Generate(repository, files); err != nil {
		return nil, err
	}
	if err := generateServiceRoutes(repository, files); err != nil {
		return nil, err
	}
	return files, nil
}

func main() {
	repository := flag.String("repo", ".", "repository root")
	flag.Parse()
	files, err := generate(*repository)
	if err != nil {
		log.Fatal(err)
	}
	for path, content := range files {
		if err := os.WriteFile(filepath.Join(*repository, path), content, 0o644); err != nil {
			log.Fatal(err)
		}
	}
}
