package main

// The catalogs become the app's CommanderTool and MultiplayerVerb enums.
//
// Tools come from the code: generate asks mcpbridge which tools each role gets
// and rewrites catalog/mcp-tools.json to match, so a tool registered in Go
// reaches Swift with one `make generate`. Tray verbs come from the catalog as
// written: whether the app sends a verb is a decision, not something to read
// from the helper.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agentcommander/internal/mcpbridge"
)

const (
	toolCatalog   = "plugin-api/catalog/mcp-tools.json"
	verbCatalog   = "plugin-api/catalog/tray-verbs.json"
	enumFile      = "Sources/AgentCommander/ContractCatalog.generated.swift"
	catalogNotice = "Code generated from plugin-api/catalog/*.json by `make generate`. DO NOT EDIT."
	toolPrefix    = "commander_"
)

// roles are the session roles a tool can be registered for, in catalog order.
var roles = []string{"coordinator", "worker"}

type tool struct {
	Name  string   `json:"name"`
	Case  string   `json:"case"`
	Roles []string `json:"roles"`
}

type verb struct {
	Verb     string `json:"verb"`
	Case     string `json:"case"`
	Doc      string `json:"doc,omitempty"`
	App      bool   `json:"app"`
	ReadOnly bool   `json:"read_only"`
}

// registeredTools lists the tool names mcpbridge registers, by role.
func registeredTools(ctx context.Context) (map[string][]string, error) {
	registered := map[string][]string{}
	for _, role := range roles {
		names, err := mcpbridge.ToolNames(ctx, role)
		if err != nil {
			return nil, fmt.Errorf("list %s tools: %w", role, err)
		}
		registered[role] = names
	}
	return registered, nil
}

// refreshTools returns the catalog as the bridge has it. A listed tool keeps
// its place and its case name and takes its roles from the bridge. A tool no
// role gets any more is dropped. A new tool goes to the end, in name order,
// with a case name made from its tool name.
func refreshTools(listed []tool, registered map[string][]string) []tool {
	rolesOf := func(name string) []string {
		var held []string
		for _, role := range roles {
			if slices.Contains(registered[role], name) {
				held = append(held, role)
			}
		}
		return held
	}
	var out []tool
	known := map[string]bool{}
	for _, entry := range listed {
		known[entry.Name] = true
		if held := rolesOf(entry.Name); held != nil {
			out = append(out, tool{Name: entry.Name, Case: entry.Case, Roles: held})
		}
	}
	var added []string
	for _, role := range roles {
		for _, name := range registered[role] {
			if !known[name] {
				known[name] = true
				added = append(added, name)
			}
		}
	}
	slices.Sort(added)
	for _, name := range added {
		out = append(out, tool{Name: name, Case: caseName(strings.TrimPrefix(name, toolPrefix)), Roles: rolesOf(name)})
	}
	return out
}

func readCatalog[T any](repository, path, key string) ([]T, error) {
	raw, err := os.ReadFile(filepath.Join(repository, path))
	if err != nil {
		return nil, err
	}
	var catalog map[string][]T
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return catalog[key], nil
}

// catalogs adds the refreshed tool catalog and the Swift enums to files.
func catalogs(repository string, registered map[string][]string, files map[string][]byte) error {
	listed, err := readCatalog[tool](repository, toolCatalog, "tools")
	if err != nil {
		return err
	}
	verbs, err := readCatalog[verb](repository, verbCatalog, "verbs")
	if err != nil {
		return err
	}
	tools := refreshTools(listed, registered)
	catalog, err := json.MarshalIndent(map[string][]tool{"tools": tools}, "", "  ")
	if err != nil {
		return err
	}
	swift, err := writeEnums(tools, verbs)
	if err != nil {
		return err
	}
	files[toolCatalog] = append(catalog, '\n')
	files[enumFile] = swift
	return nil
}

type enumCase struct{ name, value, doc string }

func writeEnums(tools []tool, verbs []verb) ([]byte, error) {
	var toolCases, verbCases []enumCase
	for _, entry := range tools {
		doc := ""
		if !slices.Contains(entry.Roles, "worker") {
			doc = "Coordinator only."
		} else if !slices.Contains(entry.Roles, "coordinator") {
			doc = "Worker only."
		}
		toolCases = append(toolCases, enumCase{entry.Case, entry.Name, doc})
	}
	for _, entry := range verbs {
		// The helper serves verbs the app never sends; those stay out of the enum.
		if entry.App {
			verbCases = append(verbCases, enumCase{entry.Case, entry.Verb, entry.Doc})
		}
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "// %s\n", catalogNotice)
	err := writeEnum(&b, "CommanderTool", "String, CaseIterable, Sendable", toolCases,
		"One MCP tool Commander registers for a managed session (internal/mcpbridge), in catalog",
		"order. Its label, symbol, domain and name parsing are in CommanderToolCatalog.swift; a new",
		"tool does not compile until it has them.")
	if err != nil {
		return nil, err
	}
	err = writeEnum(&b, "MultiplayerVerb", "String, Sendable, CaseIterable", verbCases,
		"One helper verb the app sends. Each invocation is `commander-network tray <verb>` with one",
		"JSON object on stdin. The helper serves more verbs than these: the catalog marks the app's.")
	return b.Bytes(), err
}

func writeEnum(b *bytes.Buffer, name, conformances string, cases []enumCase, doc ...string) error {
	b.WriteString("\n")
	for _, line := range doc {
		fmt.Fprintf(b, "/// %s\n", line)
	}
	fmt.Fprintf(b, "enum %s: %s {\n", name, conformances)
	seen := map[string]string{}
	for _, c := range cases {
		if other, ok := seen[c.name]; ok {
			return fmt.Errorf("%s: %q and %q are both case %s", name, other, c.value, c.name)
		}
		seen[c.name] = c.value
		for _, line := range wrap(c.doc, 96) {
			fmt.Fprintf(b, "    /// %s\n", line)
		}
		escaped := swiftName(c.name)
		if escaped == c.value {
			fmt.Fprintf(b, "    case %s\n", escaped)
		} else {
			fmt.Fprintf(b, "    case %s = %q\n", escaped, c.value)
		}
	}
	b.WriteString("}\n")
	return nil
}

// wrap breaks text into lines of at most width characters, at spaces.
func wrap(text string, width int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" && len(line)+1+len(word) > width {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}
