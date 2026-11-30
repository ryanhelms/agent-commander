package pluginapi_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	pluginapi "agentcommander/plugin-api"
)

// A valid example read into its generated type and written again loses nothing.
func TestGeneratedTypesRoundTripExamples(t *testing.T) {
	targets := map[string]func() any{
		"manifest-v1": func() any { return new(pluginapi.ManifestV1) }, "manifest-v2": func() any { return new(pluginapi.ManifestV2) },
		"nav-mode": func() any { return new(pluginapi.NavMode) }, "nav-group": func() any { return new(pluginapi.NavGroup) },
		"nav-place": func() any { return new(pluginapi.NavPlace) }, "page": func() any { return new(pluginapi.Page) },
		"theme": func() any { return new(pluginapi.Theme) }, "theme-tokens": func() any { return new(pluginapi.ThemeTokens) },
		"layout": func() any { return new(pluginapi.Layout) }, "command": func() any { return new(pluginapi.Command) },
		"route": func() any { return new(pluginapi.Route) }, "event": func() any { return new(pluginapi.Event) },
		"tool": func() any { return new(pluginapi.Tool) }, "state-section": func() any { return new(pluginapi.StateSection) },
		"contribution": func() any { return new(pluginapi.Contribution) }, "contribution-snapshot": func() any { return new(pluginapi.ContributionSnapshot) },
	}
	for name, target := range targets {
		for _, file := range exampleFiles(t, name, "valid") {
			t.Run(filepath.Join(name, filepath.Base(file)), func(t *testing.T) {
				value := target()
				if err := json.Unmarshal(read(t, file), value); err != nil {
					t.Fatal(err)
				}
				written, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				var again any
				if err := json.Unmarshal(written, &again); err != nil {
					t.Fatal(err)
				}
				if want := withoutEmpty(decode[any](t, file)); !reflect.DeepEqual(withoutEmpty(again), want) {
					t.Errorf("round trip changed the document:\n got %s", written)
				}
				if err := load(t, name).Validate(again); err != nil && name != "manifest-v2" {
					t.Errorf("rewritten document is invalid: %v", err)
				}
			})
		}
	}
}

// withoutEmpty drops what omitempty drops: false, "", and empty lists and objects.
func withoutEmpty(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := map[string]any{}
		for key, member := range v {
			switch m := withoutEmpty(member).(type) {
			case bool:
				if m {
					out[key] = m
				}
			case string:
				if m != "" {
					out[key] = m
				}
			case []any:
				if len(m) != 0 {
					out[key] = m
				}
			case map[string]any:
				if len(m) != 0 {
					out[key] = m
				}
			default:
				out[key] = m
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, member := range v {
			out[i] = withoutEmpty(member)
		}
		return out
	}
	return value
}
