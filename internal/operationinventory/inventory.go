// Package operationinventory compares operation inventory snapshots. It does not
// authenticate their origin or enforce authorization.
package operationinventory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
	"github.com/google/jsonschema-go/jsonschema"
)

type inventoryCommand struct {
	Name       string          `json:"name"`
	Dispatcher string          `json:"dispatcher"`
	InUsage    bool            `json:"in_usage"`
	Options    []commandOption `json:"options,omitempty"`
}
type commandOption struct {
	Field   string `json:"field"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Default string `json:"default"`
}
type inventoryRoute struct {
	Pattern string   `json:"pattern"`
	Classes []string `json:"classes"`
	Worker  string   `json:"worker"`
	Hosted  bool     `json:"hosted"`
}
type inventoryMCP struct {
	Name         string          `json:"name"`
	Roles        []string        `json:"roles"`
	InputSchema  json.RawMessage `json:"input_schema"`
	SchemaHash   string          `json:"schema_sha256"`
	OutputSchema json.RawMessage `json:"output_schema"`
	OutputHash   string          `json:"output_schema_sha256,omitempty"`
}
type inventoryBinding struct {
	Owner     string          `json:"owner"`
	ID        string          `json:"id"`
	Version   int             `json:"version"`
	Route     string          `json:"route"`
	Operation json.RawMessage `json:"operation"`
}
type inventoryUnresolved struct {
	Scope  string `json:"scope"`
	Reason string `json:"reason"`
}

func canonicalSchema(raw json.RawMessage) (json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func CompareLegacy(baseRaw, candidateRaw []byte) error {
	base, err := parseComparableInventory(baseRaw)
	if err != nil {
		return fmt.Errorf("base inventory: %w", err)
	}
	candidate, err := parseComparableInventory(candidateRaw)
	if err != nil {
		return fmt.Errorf("candidate inventory: %w", err)
	}
	for scope, reason := range candidate.gaps {
		if old, ok := base.gaps[scope]; !ok || old != reason {
			return fmt.Errorf("new unresolved gap %q: %q", scope, reason)
		}
	}
	for _, pair := range []struct {
		label         string
		before, after map[string]string
	}{
		{"command", base.commands, candidate.commands}, {"option", base.options, candidate.options}, {"route", base.routes, candidate.routes},
		{"MCP tool", base.tools, candidate.tools}, {"binding", base.bindings, candidate.bindings},
	} {
		for id, old := range pair.before {
			current, ok := pair.after[id]
			if !ok {
				return fmt.Errorf("%s %q disappeared", pair.label, id)
			}
			if current != old {
				return fmt.Errorf("%s %q metadata changed", pair.label, id)
			}
		}
	}
	return nil
}

type comparableInventory struct {
	commands, options, routes, tools, bindings, gaps map[string]string
}

// rejectDuplicateJSON validates a single bounded document before any decoder
// can silently collapse duplicate keys. This does not authorize an inventory.
func ValidateJSON(raw []byte) error {
	if len(raw) == 0 || len(raw) > 8<<20 || !utf8.Valid(raw) || !json.Valid(raw) || !validSurrogates(raw) {
		return errors.New("empty, oversized or non-UTF-8 inventory")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 128 {
			return errors.New("inventory nesting too deep")
		}
		token, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			keys := make(map[string]bool)
			for d.More() {
				keyToken, err := d.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok || keys[key] {
					return errors.New("duplicate or invalid object key")
				}
				keys[key] = true
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim('}') {
				return errors.New("invalid object")
			}
		case '[':
			for d.More() {
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim(']') {
				return errors.New("invalid array")
			}
		default:
			return errors.New("unexpected JSON delimiter")
		}
		return nil
	}
	if err := walk(0); err != nil {
		return err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing JSON")
	}
	return nil
}

// JSON's grammar permits escaped lone surrogates, but Go's decoder would
// silently replace them. Reject them before checking decoded key uniqueness.
func validSurrogates(raw []byte) bool {
	inString := false
	for i := 0; i < len(raw); i++ {
		if !inString {
			if raw[i] == '"' {
				inString = true
			}
			continue
		}
		if raw[i] == '"' {
			inString = false
			continue
		}
		if raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw) {
			return false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		code, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if code >= 0xdc00 && code <= 0xdfff {
			return false
		}
		if code >= 0xd800 && code <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return !inString
}

func requiredFields(raw json.RawMessage, required []string, optional ...string) error {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return errors.New("expected an object")
	}
	allowed := make(map[string]bool)
	for _, key := range required {
		allowed[key] = true
		value, ok := object[key]
		if !ok {
			return fmt.Errorf("missing field %q", key)
		}
		if key != "output_schema" && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("null field %q", key)
		}
	}
	for _, key := range optional {
		allowed[key] = true
	}
	for key := range object {
		if !allowed[key] {
			return fmt.Errorf("unexpected field %q", key)
		}
		if key != "output_schema" && bytes.Equal(bytes.TrimSpace(object[key]), []byte("null")) {
			return fmt.Errorf("null field %q", key)
		}
	}
	return nil
}

func nonempty(s string) bool { return strings.TrimSpace(s) != "" }

// HTTP method tokens are not restricted to the methods in today's snapshot.
func validHTTPMethod(method string) bool {
	if method == "" {
		return false
	}
	for _, c := range method {
		if !('A' <= c && c <= 'Z') && !('a' <= c && c <= 'z') && !('0' <= c && c <= '9') && !strings.ContainsRune("!#$%&'*+-.^_`|~", c) {
			return false
		}
	}
	return true
}
func normalizedStrings(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, errors.New("empty list")
	}
	out := slices.Clone(in)
	slices.Sort(out)
	for i, s := range out {
		if !nonempty(s) || i > 0 && out[i-1] == s {
			return nil, errors.New("empty or duplicate list value")
		}
	}
	return out, nil
}

func objectSchema(raw json.RawMessage) (string, error) {
	var schema map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&schema); err != nil || schema == nil || schema["type"] != "object" {
		return "", errors.New("schema must describe an object")
	}
	var definition jsonschema.Schema
	if err := json.Unmarshal(raw, &definition); err != nil {
		return "", errors.New("invalid schema")
	}
	if definition.Type != "object" {
		return "", errors.New("ambiguous object schema type")
	}
	if _, err := definition.Resolve(nil); err != nil {
		return "", errors.New("schema must be self-contained")
	}
	canonical, err := json.Marshal(schema)
	if err != nil {
		return "", err
	}
	return string(canonical), nil
}

func parseComparableInventory(raw []byte) (comparableInventory, error) {
	out := comparableInventory{map[string]string{}, map[string]string{}, map[string]string{}, map[string]string{}, map[string]string{}, map[string]string{}}
	if err := ValidateJSON(raw); err != nil {
		return out, err
	}
	if err := requiredFields(raw, []string{"version", "commands", "routes", "mcp", "bindings", "unresolved"}); err != nil {
		return out, err
	}
	var parts struct {
		Version    int               `json:"version"`
		Commands   []json.RawMessage `json:"commands"`
		Routes     []json.RawMessage `json:"routes"`
		MCP        []json.RawMessage `json:"mcp"`
		Bindings   []json.RawMessage `json:"bindings"`
		Unresolved []json.RawMessage `json:"unresolved"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&parts); err != nil {
		return out, err
	}
	if parts.Version != 1 || len(parts.Commands) == 0 || len(parts.Routes) == 0 || len(parts.MCP) == 0 || parts.Bindings == nil || parts.Unresolved == nil {
		return out, errors.New("missing or unsupported inventory sections")
	}
	put := func(values map[string]string, id, value string) error {
		if !nonempty(id) {
			return errors.New("empty inventory identity")
		}
		if _, exists := values[id]; exists {
			return fmt.Errorf("duplicate inventory identity %q", id)
		}
		values[id] = value
		return nil
	}
	for _, raw := range parts.Commands {
		if err := requiredFields(raw, []string{"name", "dispatcher", "in_usage"}, "options"); err != nil {
			return out, err
		}
		var c inventoryCommand
		if err := json.Unmarshal(raw, &c); err != nil {
			return out, err
		}
		if c.Dispatcher != "call" && c.Dispatcher != "run" {
			return out, errors.New("invalid command dispatcher")
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return out, err
		}
		if value, ok := fields["options"]; ok {
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || len(c.Options) == 0 {
				return out, errors.New("invalid command options")
			}
			var rawOptions []json.RawMessage
			if err := json.Unmarshal(value, &rawOptions); err != nil {
				return out, err
			}
			for i, option := range c.Options {
				if err := requiredFields(rawOptions[i], []string{"field", "name", "type", "default"}); err != nil {
					return out, err
				}
				if !nonempty(option.Name) || !nonempty(option.Field) || option.Type != "string" {
					return out, errors.New("invalid command option")
				}
				encoded, _ := json.Marshal(option)
				if err := put(out.options, c.Name+"/"+option.Name, string(encoded)); err != nil {
					return out, err
				}
			}
		}
		c.Options = nil
		value, _ := json.Marshal(c)
		if err := put(out.commands, c.Name, string(value)); err != nil {
			return out, err
		}
	}
	for _, raw := range parts.Routes {
		if err := requiredFields(raw, []string{"pattern", "classes", "worker", "hosted"}); err != nil {
			return out, err
		}
		var route inventoryRoute
		if err := json.Unmarshal(raw, &route); err != nil {
			return out, err
		}
		var err error
		route.Classes, err = normalizedStrings(route.Classes)
		if err != nil {
			return out, err
		}
		method, path, found := strings.Cut(route.Pattern, " ")
		if !found || !validHTTPMethod(method) || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, " \t\r\n") {
			return out, errors.New("invalid route pattern")
		}
		for _, class := range route.Classes {
			if !slices.Contains([]string{"owner", "worker", "client", "plugin", "device"}, class) {
				return out, errors.New("invalid route class")
			}
		}
		if slices.Contains(route.Classes, "worker") != (route.Worker != "") || (route.Worker != "" && !slices.Contains([]string{"self", "supervisor", "project", "coordinator"}, route.Worker)) {
			return out, errors.New("invalid worker relation")
		}
		value, _ := json.Marshal(route)
		if err := put(out.routes, route.Pattern, string(value)); err != nil {
			return out, err
		}
	}
	for _, raw := range parts.MCP {
		if err := requiredFields(raw, []string{"name", "roles", "input_schema", "schema_sha256", "output_schema"}, "output_schema_sha256"); err != nil {
			return out, err
		}
		var tool inventoryMCP
		if err := json.Unmarshal(raw, &tool); err != nil {
			return out, err
		}
		var err error
		tool.Roles, err = normalizedStrings(tool.Roles)
		if err != nil {
			return out, err
		}
		input, err := objectSchema(tool.InputSchema)
		if err != nil {
			return out, err
		}
		inputHash := sha256.Sum256([]byte(input))
		if tool.SchemaHash != hex.EncodeToString(inputHash[:]) {
			return out, errors.New("MCP input schema hash mismatch")
		}
		tool.InputSchema = json.RawMessage(input)
		if bytes.Equal(bytes.TrimSpace(tool.OutputSchema), []byte("null")) {
			if tool.OutputHash != "" {
				return out, errors.New("unexpected MCP output hash")
			}
			tool.OutputSchema = nil
		} else {
			output, err := objectSchema(tool.OutputSchema)
			if err != nil {
				return out, err
			}
			outputHash := sha256.Sum256([]byte(output))
			if tool.OutputHash != hex.EncodeToString(outputHash[:]) {
				return out, errors.New("MCP output schema hash mismatch")
			}
			tool.OutputSchema = json.RawMessage(output)
		}
		value, _ := json.Marshal(tool)
		if err := put(out.tools, tool.Name, string(value)); err != nil {
			return out, err
		}
	}
	seenOperations := make(map[string]bool)
	seenRoutes := make(map[string]bool)
	for _, raw := range parts.Bindings {
		if err := requiredFields(raw, []string{"owner", "id", "version", "route", "operation"}); err != nil {
			return out, err
		}
		var binding inventoryBinding
		if err := json.Unmarshal(raw, &binding); err != nil {
			return out, err
		}
		if !nonempty(binding.Owner) || !nonempty(binding.ID) || binding.Version < 1 {
			return out, errors.New("invalid binding identity")
		}
		if binding.ID != binding.Owner && !strings.HasPrefix(binding.ID, binding.Owner+".") {
			return out, errors.New("binding is outside owner namespace")
		}
		if _, ok := out.routes[binding.Route]; !ok {
			return out, errors.New("binding references missing route")
		}
		operationKey, _ := json.Marshal([]any{binding.ID, binding.Version})
		if seenOperations[string(operationKey)] || seenRoutes[binding.Route] {
			return out, errors.New("duplicate operation or bound route")
		}
		seenOperations[string(operationKey)], seenRoutes[binding.Route] = true, true
		var operation struct {
			ID      string          `json:"id"`
			Version int             `json:"version"`
			Input   json.RawMessage `json:"input_schema"`
			Result  json.RawMessage `json:"result_schema"`
			Error   json.RawMessage `json:"error_schema"`
		}
		if err := json.Unmarshal(binding.Operation, &operation); err != nil || operation.ID != binding.ID || operation.Version != binding.Version {
			return out, errors.New("invalid bound operation")
		}
		entries, problems := plugins.Operations(pluginapi.ContributionSnapshot{Contributions: []pluginapi.Contribution{{Point: plugins.OperationPoint, Owner: binding.Owner, OwnerVersion: "inventory", System: true, Value: binding.Operation}}})
		if len(entries) != 1 || len(problems) != 0 {
			return out, errors.New("invalid operation descriptor")
		}
		for _, schema := range []json.RawMessage{operation.Input, operation.Result, operation.Error} {
			if _, err := objectSchema(schema); err != nil {
				return out, err
			}
		}
		canonical, err := canonicalSchema(binding.Operation)
		if err != nil {
			return out, err
		}
		binding.Operation = canonical
		// JSON encoding an identity tuple avoids collisions between separator-bearing IDs.
		identity, _ := json.Marshal([]any{binding.Owner, binding.ID, binding.Version})
		value, _ := json.Marshal(binding)
		if err := put(out.bindings, string(identity), string(value)); err != nil {
			return out, err
		}
	}
	for _, raw := range parts.Unresolved {
		if err := requiredFields(raw, []string{"scope", "reason"}); err != nil {
			return out, err
		}
		var gap inventoryUnresolved
		if err := json.Unmarshal(raw, &gap); err != nil {
			return out, err
		}
		if !nonempty(gap.Reason) {
			return out, errors.New("empty gap reason")
		}
		if err := put(out.gaps, gap.Scope, gap.Reason); err != nil {
			return out, err
		}
	}
	return out, nil
}

// ValidateInventory checks the version 1 inventory structure.
func ValidateInventory(raw []byte) error { _, err := parseComparableInventory(raw); return err }
