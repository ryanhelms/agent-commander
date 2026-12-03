package delegategen

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pluginapi "agentcommander/plugin-api"
)

func TestDelegationDescriptionMatchesContributionSchema(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("../../..", Source))
	if err != nil {
		t.Fatal(err)
	}
	schema, err := pluginapi.Schema("operation-entry")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name        string
		description any
		valid       bool
	}{
		{"empty", "", false},
		{"ASCII whitespace", " \t\n\r\f", false},
		{"one rune", "x", true},
		{"maximum ASCII runes", strings.Repeat("x", 1024), true},
		{"one over ASCII maximum", strings.Repeat("x", 1025), false},
		{"maximum multibyte runes", strings.Repeat("🦊", 1024), true},
		{"one over multibyte maximum", strings.Repeat("🦊", 1025), false},
		{"mixed whitespace and nonspace", " \tx", true},
		{"non ASCII space follows host regexp", "\u00a0", true},
		{"null", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			op(doc)["description"] = tc.description
			changed, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			_, genErr := Code(changed)
			schemaErr := schema.Validate(op(doc))
			if (genErr == nil) != tc.valid || (schemaErr == nil) != tc.valid {
				t.Fatalf("want valid %t: generator=%v schema=%v", tc.valid, genErr, schemaErr)
			}
		})
	}
}
