package delegategen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"agentcommander.network/hostkit/argumentdigest"
)

const Source = "internal/agentsoperations/delegate_bindings.json"
const Output = "internal/agentsoperations/delegate_generated.go"

type delegateField struct {
	Field       string `json:"field"`
	Go          string `json:"go"`
	CLI         string `json:"cli"`
	MCP         string `json:"mcp"`
	Description string `json:"description"`
}
type delegateBinding struct {
	Version        int             `json:"version"`
	Operation      json.RawMessage `json:"operation"`
	CLIRun         string          `json:"cli_run"`
	CLIParent      string          `json:"cli_parent"`
	MCPRun         string          `json:"mcp_run"`
	MCPParent      string          `json:"mcp_parent"`
	CLIEmpty       string          `json:"cli_empty"`
	MCPEmpty       string          `json:"mcp_empty"`
	MCPKind        string          `json:"mcp_kind"`
	Fields         []delegateField `json:"fields"`
	CLINames       []string        `json:"cli_names"`
	MCPName        string          `json:"mcp_name"`
	MCPDescription string          `json:"mcp_description"`
	MCPRoles       []string        `json:"mcp_roles"`
	Protected      struct {
		CLIName        string          `json:"cli_name"`
		MCPName        string          `json:"mcp_name"`
		MCPDescription string          `json:"mcp_description"`
		RouteSuffix    string          `json:"route_suffix"`
		Operation      json.RawMessage `json:"operation"`
	} `json:"protected"`
}

// objectKeys requires exact JSON spellings; encoding/json otherwise matches
// struct fields case-insensitively and can accept a different schema.
func objectKeys(raw []byte, required, optional []string) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("expected object")
	}
	allowed := make(map[string]bool, len(required)+len(optional))
	for _, key := range required {
		allowed[key] = true
		if _, ok := obj[key]; !ok {
			return nil, fmt.Errorf("missing field %s", key)
		}
	}
	for _, key := range optional {
		allowed[key] = true
	}
	for key := range obj {
		if !allowed[key] {
			return nil, fmt.Errorf("unsupported field %s", key)
		}
	}
	return obj, nil
}

func Generate(repository string, files map[string][]byte) error {
	raw, err := os.ReadFile(filepath.Join(repository, Source))
	if err != nil {
		return err
	}
	code, err := Code(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", Source, err)
	}
	files[Output] = code
	return nil
}

var descriptionNonspace = regexp.MustCompile(`\S`)

func Code(raw []byte) ([]byte, error) {
	var b delegateBinding
	if _, err := argumentdigest.CanonicalV1(raw); err != nil {
		return nil, err
	}
	root, err := objectKeys(raw, []string{"version", "operation", "cli_run", "cli_parent", "mcp_run", "mcp_parent", "cli_empty", "mcp_empty", "mcp_kind", "fields", "cli_names", "mcp_name", "mcp_description", "mcp_roles", "protected"}, nil)
	if err != nil {
		return nil, err
	}
	if _, err := objectKeys(root["protected"], []string{"cli_name", "mcp_name", "mcp_description", "route_suffix", "operation"}, nil); err != nil {
		return nil, err
	}
	var rawFields []json.RawMessage
	if err := json.Unmarshal(root["fields"], &rawFields); err != nil {
		return nil, err
	}
	for _, field := range rawFields {
		if _, err := objectKeys(field, []string{"field", "go", "cli", "mcp", "description"}, nil); err != nil {
			return nil, err
		}
	}
	operation, err := objectKeys(root["operation"], []string{"id", "version", "description", "input_schema", "result_schema", "error_schema", "authority", "retry", "progress"}, nil)
	if err != nil {
		return nil, err
	}
	if _, err := objectKeys(operation["input_schema"], []string{"type", "required", "properties"}, nil); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&b); err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(b.CLINames, []string{"delegate", "delegate-coding"}) || b.MCPName != "commander_delegate" || b.MCPDescription != "Launch a managed worker under your assignment in this run." || !reflect.DeepEqual(b.MCPRoles, []string{"coordinator", "worker"}) || b.Version != 1 || b.CLIRun != "positional" || b.CLIParent != "positional" || b.MCPRun != "session" || b.MCPParent != "session" || b.CLIEmpty != "omit" || b.MCPEmpty != "include" || b.MCPKind != "string" {
		return nil, fmt.Errorf("unsupported delegation adapter semantics")
	}
	if b.Protected.CLIName != "delegate-protected" || b.Protected.MCPName != "commander_delegate_protected" || b.Protected.RouteSuffix != "/delegations-v2" || b.Protected.MCPDescription != "Request protected delegation. The service may report that protected execution is unavailable." {
		return nil, fmt.Errorf("unsupported protected delegation adapter semantics")
	}
	if _, err := objectKeys(b.Protected.Operation, []string{"id", "version", "description", "input_schema", "result_schema", "error_schema", "authority", "retry", "progress"}, nil); err != nil {
		return nil, err
	}
	var protectedOp struct {
		ID          string          `json:"id"`
		Version     int             `json:"version"`
		Description string          `json:"description"`
		Input       json.RawMessage `json:"input_schema"`
		Result      json.RawMessage `json:"result_schema"`
		Error       json.RawMessage `json:"error_schema"`
		Authority   json.RawMessage `json:"authority"`
		Retry       string          `json:"retry"`
		Progress    string          `json:"progress"`
	}
	if err := json.Unmarshal(b.Protected.Operation, &protectedOp); err != nil {
		return nil, err
	}
	if protectedOp.ID != "commander.agents.delegate" || protectedOp.Version != 2 || protectedOp.Retry != "none" || protectedOp.Progress != "none" || utf8.RuneCountInString(protectedOp.Description) > 1024 || !descriptionNonspace.MatchString(protectedOp.Description) {
		return nil, fmt.Errorf("unsupported protected operation metadata")
	}
	for _, item := range []struct {
		name     string
		got      json.RawMessage
		expected string
	}{
		{"input_schema", protectedOp.Input, `{"type":"object","additionalProperties":false,"required":["run_id","name","task"],"properties":{"run_id":{"type":"string","minLength":1,"description":"A valid local API identifier segment: not dot or dot-dot and no slash, backslash, question mark, hash, or percent."},"parent_id":{"type":"string"},"name":{"type":"string","minLength":1,"description":"Must contain a non-whitespace character after Unicode whitespace trimming."},"task":{"type":"string","minLength":1,"description":"Must contain a non-whitespace character after Unicode whitespace trimming."},"client":{"type":"string","description":"requested client"},"host":{"type":"string","description":"requested host"},"kind":{"type":"string","description":"research, review, or coding","enum":["","research","review","coding"]},"idempotency_key":{"type":"string","description":"Request idempotency key; at most 256 UTF-8 bytes. Empty is omitted."}}}`},
		{"result_schema", protectedOp.Result, `{"type":"object"}`},
		{"error_schema", protectedOp.Error, `{"type":"object"}`},
		{"authority", protectedOp.Authority, `{"action":"agent.delegate"}`},
	} {
		actual, err := argumentdigest.CanonicalV1(item.got)
		if err != nil {
			return nil, fmt.Errorf("unsupported protected %s", item.name)
		}
		expected, err := argumentdigest.CanonicalV1([]byte(item.expected))
		if err != nil || !bytes.Equal(actual, expected) {
			return nil, fmt.Errorf("unsupported protected %s", item.name)
		}
	}
	var op struct {
		ID          string `json:"id"`
		Version     int    `json:"version"`
		Description string `json:"description"`
		Input       struct {
			Type       string                     `json:"type"`
			Required   []string                   `json:"required"`
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"input_schema"`
		Result    json.RawMessage `json:"result_schema"`
		Error     json.RawMessage `json:"error_schema"`
		Authority json.RawMessage `json:"authority"`
		Retry     string          `json:"retry"`
		Progress  string          `json:"progress"`
	}
	od := json.NewDecoder(bytes.NewReader(b.Operation))
	od.DisallowUnknownFields()
	if err := od.Decode(&op); err != nil {
		return nil, err
	}
	// Metadata is a compatibility assertion for this fixed adapter, not an
	// authorization source. Only the service can authorize the actual call.
	for _, item := range []struct {
		name     string
		got      json.RawMessage
		expected string
	}{
		{"result_schema", op.Result, `{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`},
		{"error_schema", op.Error, `{"type":"object"}`},
		{"authority", op.Authority, `{"action":"agent.delegate"}`},
	} {
		actual, err := argumentdigest.CanonicalV1(item.got)
		if err != nil {
			return nil, fmt.Errorf("unsupported %s", item.name)
		}
		expected, err := argumentdigest.CanonicalV1([]byte(item.expected))
		if err != nil || !bytes.Equal(actual, expected) {
			return nil, fmt.Errorf("unsupported %s", item.name)
		}
	}
	if op.Retry != "idempotency_key" || op.Progress != "none" {
		return nil, fmt.Errorf("unsupported retry or progress semantics")
	}
	// Match operation-entry's minLength, maxLength and pattern, using the
	// same Unicode rune counting and Go regexp semantics as the host validator.
	descriptionLength := utf8.RuneCountInString(op.Description)
	if descriptionLength < 1 || descriptionLength > 1024 || !descriptionNonspace.MatchString(op.Description) {
		return nil, fmt.Errorf("unsupported operation description")
	}
	if op.ID != "commander.agents.delegate" || op.Version != 1 || op.Input.Type != "object" || len(op.Input.Properties) != 8 {
		return nil, fmt.Errorf("unsupported operation descriptor")
	}
	required := append([]string(nil), op.Input.Required...)
	sort.Strings(required)
	if !reflect.DeepEqual(required, []string{"name", "run_id", "task"}) {
		return nil, fmt.Errorf("unsupported required fields")
	}
	permitted := map[string]bool{"run_id": true, "parent_id": true, "name": true, "task": true, "client": true, "host": true, "kind": true, "idempotency_key": true}
	for name, raw := range op.Input.Properties {
		if !permitted[name] {
			return nil, fmt.Errorf("unsupported property %s", name)
		}
		if _, err := objectKeys(raw, []string{"type"}, []string{"enum"}); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		var property struct {
			Type string          `json:"type"`
			Enum json.RawMessage `json:"enum,omitempty"`
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if err := d.Decode(&property); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		var allowed []string
		if name == "kind" {
			if err := json.Unmarshal(property.Enum, &allowed); err != nil || !reflect.DeepEqual(allowed, []string{"", "research", "review", "coding"}) {
				return nil, fmt.Errorf("unsupported kind enum")
			}
		} else if property.Enum != nil {
			return nil, fmt.Errorf("unsupported enum on %s", name)
		}
		if property.Type != "string" {
			return nil, fmt.Errorf("unsupported property %s", name)
		}
	}
	expected := map[string]struct{ goName, cli, mcp string }{"name": {"Name", "name", "required"}, "task": {"Task", "task", "required"}, "client": {"Client", "flag", "optional"}, "host": {"Host", "flag", "optional"}, "kind": {"Kind", "flag", "optional"}, "idempotency_key": {"Key", "flag", "optional"}}
	if len(b.Fields) != len(expected) {
		return nil, fmt.Errorf("incomplete delegation fields")
	}
	seen := map[string]bool{}
	for _, f := range b.Fields {
		e, ok := expected[f.Field]
		if !ok || seen[f.Field] || f.Go != e.goName || f.CLI != e.cli || f.MCP != e.mcp || (f.MCP == "required" && f.Description != "") || (f.MCP == "optional" && f.Description == "") {
			return nil, fmt.Errorf("unsupported field mapping %q", f.Field)
		}
		seen[f.Field] = true
	}
	// Fix ordering independently of input so regeneration is deterministic.
	order := map[string]int{"name": 0, "task": 1, "client": 2, "host": 3, "kind": 4, "idempotency_key": 5}
	sort.Slice(b.Fields, func(i, j int) bool { return order[b.Fields[i].Field] < order[b.Fields[j].Field] })
	desc, err := json.MarshalIndent(json.RawMessage(b.Operation), "", "  ")
	if err != nil {
		return nil, err
	}
	protectedDesc, err := json.MarshalIndent(json.RawMessage(b.Protected.Operation), "", "  ")
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	fmt.Fprintln(&out, "// Code generated from internal/agentsoperations/delegate_bindings.json by make generate. DO NOT EDIT.\n\npackage agentsoperations\n\nimport \"encoding/json\"")
	fmt.Fprintf(&out, "\nconst ( DelegateCLIName = %q; DelegateCodingCLIName = %q; DelegateMCPName = %q; DelegateMCPDescription = %q )\n", b.CLINames[0], b.CLINames[1], b.MCPName, b.MCPDescription)
	fmt.Fprintf(&out, "\nconst ( ProtectedDelegateCLIName = %q; ProtectedDelegateMCPName = %q; ProtectedDelegateMCPDescription = %q; ProtectedDelegateRouteSuffix = %q )\n", b.Protected.CLIName, b.Protected.MCPName, b.Protected.MCPDescription, b.Protected.RouteSuffix)
	fmt.Fprintf(&out, "\nfunc DelegateDescriptor() json.RawMessage { return json.RawMessage(%s) }\n", strconvQuote(string(desc)))
	fmt.Fprintf(&out, "\nconst ProtectedDelegateVersion = %d\n", protectedOp.Version)
	fmt.Fprintf(&out, "\nfunc ProtectedDelegateDescriptor() json.RawMessage { return json.RawMessage(%s) }\n", strconvQuote(string(protectedDesc)))
	fmt.Fprintln(&out, "\ntype DelegateInput struct {")
	for _, f := range b.Fields {
		tag := f.Field
		if f.MCP == "optional" {
			tag += ",omitempty"
		}
		if f.Description != "" {
			fmt.Fprintf(&out, "%s string `json:%q jsonschema:%q`\n", f.Go, tag, f.Description)
		} else {
			fmt.Fprintf(&out, "%s string `json:%q`\n", f.Go, tag)
		}
	}
	fmt.Fprintln(&out, "}")
	fmt.Fprintln(&out, "\ntype ProtectedDelegateInput struct {")
	protectedDescriptions := map[string]string{"client": "requested client", "host": "requested host", "kind": "research, review, or coding", "idempotency_key": "Request idempotency key; at most 256 UTF-8 bytes. Empty is omitted."}
	for _, f := range b.Fields {
		tag := f.Field
		if f.MCP == "optional" {
			tag += ",omitempty"
			fmt.Fprintf(&out, "%s string `json:%q jsonschema:%q`\n", f.Go, tag, protectedDescriptions[f.Field])
		} else {
			fmt.Fprintf(&out, "%s string `json:%q`\n", f.Go, tag)
		}
	}
	fmt.Fprintln(&out, "}")
	var protectedInput map[string]any
	if err := json.Unmarshal(protectedOp.Input, &protectedInput); err != nil {
		return nil, err
	}
	protectedProperties := protectedInput["properties"].(map[string]any)
	delete(protectedProperties, "run_id")
	delete(protectedProperties, "parent_id")
	protectedInput["required"] = []string{"name", "task"}
	protectedSchema, err := json.Marshal(protectedInput)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(&out, "\nfunc ProtectedDelegateMCPSchema() json.RawMessage { return json.RawMessage(%q) }\n", string(protectedSchema))
	fmt.Fprintln(&out, "\nvar delegateCLIFields = map[string]bool{")
	for _, f := range b.Fields {
		fmt.Fprintf(&out, "%q: true,\n", f.Field)
	}
	fmt.Fprintln(&out, "}")
	fmt.Fprintln(&out, "\nfunc DelegateCLIInput(name, task string, values map[string]*string) DelegateInput { return DelegateInput{")
	for _, f := range b.Fields {
		if f.CLI == "name" {
			fmt.Fprintf(&out, "%s: name,\n", f.Go)
		} else if f.CLI == "task" {
			fmt.Fprintf(&out, "%s: task,\n", f.Go)
		} else {
			fmt.Fprintf(&out, "%s: *values[%q],\n", f.Go, f.Field)
		}
	}
	fmt.Fprintln(&out, "} }")
	fmt.Fprintln(&out, "\nfunc delegateRequest(parent string, in DelegateInput, includeEmpty bool) map[string]string { request := map[string]string{\"parent_id\": parent}")
	for _, f := range b.Fields {
		if f.CLI == "flag" {
			fmt.Fprintf(&out, "if includeEmpty || in.%s != \"\" { request[%q] = in.%s }\n", f.Go, f.Field, f.Go)
		} else {
			fmt.Fprintf(&out, "request[%q] = in.%s\n", f.Field, f.Go)
		}
	}
	fmt.Fprintln(&out, "return request\n}")
	return format.Source(out.Bytes())
}
func strconvQuote(s string) string { return fmt.Sprintf("%q", strings.TrimSpace(s)) }
