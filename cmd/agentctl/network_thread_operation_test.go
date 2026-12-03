package main

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"
	"slices"
	"testing"

	"agentcommander/internal/mcpbridge"
	"agentcommander/internal/networkclient"
	"agentcommander/internal/service"
)

// The comparison uses the actual managed MCP server catalog and service
// contribution, not a parallel list of guessed field names.
func TestNetworkThreadOperationMatchesLiveMCPAndCLI(t *testing.T) {
	handler, err := service.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	bindings, problems := service.DeviceOperationBindings(handler)
	if len(problems) != 0 || len(bindings) != 1 {
		t.Fatalf("device contribution: %+v %v", bindings, problems)
	}
	descriptor := bindings[0].Operation
	tools, err := mcpbridge.ToolDescriptors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var live mcpbridge.ToolDescriptor
	for _, tool := range tools {
		if tool.Name == networkclient.ThreadMCPName {
			live = tool
		}
	}
	if live.Name == "" || !slices.Equal(live.Roles, []string{"coordinator"}) {
		t.Fatalf("actual tool registration: %+v", live)
	}
	type prop struct {
		Type    string          `json:"type"`
		Default json.RawMessage `json:"default"`
	}
	type shape struct {
		Type                 string          `json:"type"`
		Properties           map[string]prop `json:"properties"`
		Required             []string        `json:"required"`
		AdditionalProperties *bool           `json:"additionalProperties"`
	}
	var declared, advertised shape
	if err := json.Unmarshal(descriptor.InputSchema, &declared); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(live.InputSchema, &advertised); err != nil {
		t.Fatal(err)
	}
	assertShape := func(label string, s shape) {
		t.Helper()
		if s.Type != "object" || len(s.Properties) != 2 || len(s.Required) != 1 || s.Required[0] != "request" || s.AdditionalProperties == nil || *s.AdditionalProperties {
			t.Fatalf("%s shape: %+v", label, s)
		}
		for _, name := range []string{"request", "text"} {
			p, ok := s.Properties[name]
			if !ok || p.Type != "string" || p.Default != nil {
				t.Fatalf("%s %s: %+v", label, name, p)
			}
		}
	}
	assertShape("contribution", declared)
	assertShape("live MCP", advertised)
	if !sameThreadSchema(descriptor.InputSchema, live.InputSchema) {
		t.Fatalf("contribution and live schema differ: %s vs %s", descriptor.InputSchema, live.InputSchema)
	}
	cmd, ok := findCommand(networkclient.ThreadCLIName)
	if !ok || cmd.run == nil || cmd.call != nil {
		t.Fatalf("CLI registration: %+v", cmd)
	}
	// Both omitted and explicitly empty text must remain distinct in the actual
	// feature-owned parser and its executable request representation.
	for _, tc := range []struct {
		args    []string
		present bool
	}{{[]string{"req"}, false}, {[]string{"--text=", "req"}, true}} {
		in, err := networkclient.ParseThreadCLI(tc.args)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := in.JSON()
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		_, ok := fields["text"]
		if ok != tc.present {
			t.Fatalf("text presence: %s", raw)
		}
	}
}

// Descriptions are presentation metadata. Every other schema key remains
// significant, including a field literally named "description".
func sameThreadSchema(a, b []byte) bool {
	decode := func(raw []byte) (any, error) {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		var value any
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		if err := d.Decode(new(any)); err != io.EOF {
			if err == nil {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
		return value, nil
	}
	left, err := decode(a)
	if err != nil {
		return false
	}
	right, err := decode(b)
	if err != nil {
		return false
	}
	strip := func(v any) {
		root, ok := v.(map[string]any)
		if !ok {
			return
		}
		delete(root, "description")
		properties, ok := root["properties"].(map[string]any)
		if !ok {
			return
		}
		for _, value := range properties {
			if schema, ok := value.(map[string]any); ok {
				delete(schema, "description")
			}
		}
	}
	strip(left)
	strip(right)
	return reflect.DeepEqual(left, right)
}
func TestNetworkThreadSchemaComparisonRejectsDrift(t *testing.T) {
	base := []byte(`{"type":"object","properties":{"request":{"type":"string"},"text":{"type":"string"}},"required":["request"],"additionalProperties":false}`)
	for _, pair := range [][2]string{
		{`{"properties":{"text":{"maxLength":9007199254740992}}}`, `{"properties":{"text":{"maxLength":9007199254740993}}}`},
		{`{"$defs":{"description":{"type":"string","pattern":"a"}}}`, `{"$defs":{"description":{"type":"string","pattern":"b"}}}`},
		{`{"properties":{"text":{"const":{"description":"a"}}}}`, `{"properties":{"text":{"const":{"description":"b"}}}}`},
	} {
		if sameThreadSchema([]byte(pair[0]), []byte(pair[1])) {
			t.Fatalf("accepted meaningful description data drift: %q", pair)
		}
	}
	for _, changed := range []string{
		`{"type":"object","properties":{"request":{"type":"string"}},"required":["request"],"additionalProperties":false}`,
		`{"type":"object","properties":{"request":{"type":"string"},"text":{"type":"string","enum":["read"]}},"required":["request"],"additionalProperties":false}`,
		`{"type":"object","properties":{"request":{"type":"string"},"text":{"type":"string"},"description":{"type":"string"}},"required":["request"],"additionalProperties":false}`,
		`{"type":"object","properties":{"request":{"type":"string"},"text":{"type":"string","default":""}},"required":["request"],"additionalProperties":false}`,
		`{"type":"object","properties":{"request":{"type":"string"},"text":{"type":"string","const":{"description":"x"}}},"required":["request"],"additionalProperties":false}`,
	} {
		if sameThreadSchema(base, []byte(changed)) {
			t.Fatalf("accepted schema drift %s", changed)
		}
	}
}
