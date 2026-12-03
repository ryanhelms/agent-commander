package delegategen

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDelegationGeneratorRejectsUnsupportedBindings(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("../../..", Source))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"case variant root key", func(v map[string]any) { v["VERSION"] = v["version"]; delete(v, "version") }},
		{"case variant field key", func(v map[string]any) {
			f := v["fields"].([]any)[0].(map[string]any)
			f["FIELD"] = f["field"]
			delete(f, "field")
		}},
		{"case variant descriptor key", func(v map[string]any) { o := op(v); o["ID"] = o["id"]; delete(o, "id") }},
		{"case variant input key", func(v map[string]any) { i := input(v); i["TYPE"] = i["type"]; delete(i, "type") }},
		{"case variant property key", func(v map[string]any) {
			h := props(v)["host"].(map[string]any)
			h["TYPE"] = h["type"]
			delete(h, "type")
		}},
		{"unknown root field", func(v map[string]any) { v["extra"] = true }},
		{"unsupported version", func(v map[string]any) { v["version"] = 2 }},
		{"different parent binding", func(v map[string]any) { v["mcp_parent"] = "argument" }},
		{"different empty behavior", func(v map[string]any) { v["cli_empty"] = "include" }},
		{"unexpected role", func(v map[string]any) { v["mcp_roles"] = []string{"owner"} }},
		{"protected route cannot fall back", func(v map[string]any) { v["protected"].(map[string]any)["route_suffix"] = "/workers" }},
		{"protected CLI stays distinct", func(v map[string]any) { v["protected"].(map[string]any)["cli_name"] = "delegate" }},
		{"protected MCP stays distinct", func(v map[string]any) { v["protected"].(map[string]any)["mcp_name"] = "commander_delegate" }},
		{"protected unknown field", func(v map[string]any) { v["protected"].(map[string]any)["unknown"] = true }},
		{"protected descriptor wrong version", func(v map[string]any) { v["protected"].(map[string]any)["operation"].(map[string]any)["version"] = 1 }},
		{"protected descriptor wrong id", func(v map[string]any) {
			v["protected"].(map[string]any)["operation"].(map[string]any)["id"] = "commander.agents.other"
		}},
		{"protected descriptor unsafe retry", func(v map[string]any) {
			v["protected"].(map[string]any)["operation"].(map[string]any)["retry"] = "idempotency_key"
		}},
		{"protected descriptor drops a field", func(v map[string]any) {
			delete(v["protected"].(map[string]any)["operation"].(map[string]any)["input_schema"].(map[string]any)["properties"].(map[string]any), "host")
		}},
		{"protected descriptor accepts extra fields", func(v map[string]any) {
			v["protected"].(map[string]any)["operation"].(map[string]any)["input_schema"].(map[string]any)["additionalProperties"] = true
		}},
		{"protected descriptor claims result id", func(v map[string]any) {
			v["protected"].(map[string]any)["operation"].(map[string]any)["result_schema"] = map[string]any{"type": "object", "required": []any{"id"}}
		}},
		{"removed field", func(v map[string]any) { v["fields"] = v["fields"].([]any)[:5] }},
		{"duplicate field", func(v map[string]any) { f := v["fields"].([]any); f[1] = f[0] }},
		{"unmapped field", func(v map[string]any) { v["fields"].([]any)[2].(map[string]any)["cli"] = "ignored" }},
		{"wrong operation identity", func(v map[string]any) { op(v)["id"] = "commander.other" }},
		{"wrong operation version", func(v map[string]any) { op(v)["version"] = 2 }},
		{"wrong required fields", func(v map[string]any) { input(v)["required"] = []string{"name", "run_id"} }},
		{"weaker result", func(v map[string]any) { op(v)["result_schema"] = map[string]any{"type": "object"} }},
		{"result id wrong type", func(v map[string]any) {
			op(v)["result_schema"].(map[string]any)["properties"].(map[string]any)["id"] = map[string]any{"type": "integer"}
		}},
		{"extra result constraint", func(v map[string]any) { op(v)["result_schema"].(map[string]any)["additionalProperties"] = false }},
		{"missing result", func(v map[string]any) { delete(op(v), "result_schema") }},
		{"changed error schema", func(v map[string]any) { op(v)["error_schema"] = map[string]any{"type": "string"} }},
		{"null error schema", func(v map[string]any) { op(v)["error_schema"] = nil }},
		{"changed authority action", func(v map[string]any) { op(v)["authority"] = map[string]any{"action": "agent.other"} }},
		{"extra authority", func(v map[string]any) { op(v)["authority"].(map[string]any)["scope"] = "owner" }},
		{"changed retry", func(v map[string]any) { op(v)["retry"] = "none" }},
		{"changed progress", func(v map[string]any) { op(v)["progress"] = "stream" }},
		{"unknown descriptor property", func(v map[string]any) { op(v)["extra"] = true }},
		{"unknown schema constraint", func(v map[string]any) { input(v)["additionalProperties"] = false }},
		{"new schema field", func(v map[string]any) { props(v)["new_option"] = map[string]any{"type": "string"} }},
		{"unsupported default", func(v map[string]any) { props(v)["host"].(map[string]any)["default"] = "localhost" }},
		{"null enum is still unsupported", func(v map[string]any) { props(v)["host"].(map[string]any)["enum"] = nil }},
		{"unsupported validation", func(v map[string]any) { props(v)["host"].(map[string]any)["pattern"] = "x" }},
		{"kind mismatch changed", func(v map[string]any) { props(v)["kind"].(map[string]any)["enum"] = []string{"coding"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v map[string]any
			if err := json.Unmarshal(raw, &v); err != nil {
				t.Fatal(err)
			}
			tc.mutate(v)
			changed, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Code(changed); err == nil {
				t.Fatal("accepted unsupported binding")
			}
		})
	}
	for _, bad := range [][]byte{append(bytes.Clone(raw), []byte(` {}`)...), []byte(`{"version":1,"version":1}`)} {
		if _, err := Code(bad); err == nil {
			t.Fatal("accepted ambiguous or trailing JSON")
		}
	}
}
func op(v map[string]any) map[string]any    { return v["operation"].(map[string]any) }
func input(v map[string]any) map[string]any { return op(v)["input_schema"].(map[string]any) }
func props(v map[string]any) map[string]any { return input(v)["properties"].(map[string]any) }

func TestDelegationGeneratorUsesMappingAndIsDeterministic(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("../../..", Source))
	if err != nil {
		t.Fatal(err)
	}
	a, err := Code(raw)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Code(raw)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatal("generator is not deterministic")
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	v["fields"].([]any)[2].(map[string]any)["description"] = "revised client description"
	changed, _ := json.Marshal(v)
	b, err = Code(changed)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a, b) || !bytes.Contains(b, []byte("revised client description")) {
		t.Fatal("mapping change did not reach generated MCP input")
	}
}

func TestDelegationGeneratorAcceptsSupportedMetadata(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("../../..", Source))
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	// The same v1 result shape can be represented with different JSON object order.
	op(v)["result_schema"] = json.RawMessage(`{"properties":{"id":{"type":"string"}},"required":["id"],"type":"object"}`)
	raw, err = json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Code(raw); err != nil {
		t.Fatalf("supported metadata rejected: %v", err)
	}
}

func TestDelegationGeneratorJSONKeyAliases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("../../..", Source))
	if err != nil {
		t.Fatal(err)
	}
	original := []byte(`"type": "string"`)
	if !bytes.Contains(raw, original) {
		t.Fatal("missing test member")
	}
	for _, tc := range []struct {
		name        string
		replacement []byte
		valid       bool
	}{
		{"equivalent escaped spelling", []byte(`"\u0074ype": "string"`), true},
		{"case alias with escapes", []byte(`"\u0054YPE": "string"`), false},
		{"duplicate escaped key", []byte(`"type": "string", "\u0074ype": "string"`), false},
		{"duplicate folded key", []byte(`"type": "string", "TYPE": "string"`), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := bytes.Replace(raw, original, tc.replacement, 1)
			_, err := Code(changed)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%t, err=%v", tc.valid, err)
			}
		})
	}
}
