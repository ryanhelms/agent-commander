package plugins

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"agentcommander/internal/contributions"
	pluginapi "agentcommander/plugin-api"
)

// harborExample is the appearance example as shipped in the repository.
var harborExample = filepath.Join("..", "..", "examples", "plugins", "harbor")

// The Harbor example installs from its folder with no runtime: nothing is
// probed or started, and the service publishes its theme and layout.
func TestHarborExampleInstallsWithoutAProcess(t *testing.T) {
	state := t.TempDir()
	// Install reads the environment only to launch the probe process.
	launched := func() []string { t.Fatal("install launched a process"); return nil }
	record, err := Install(context.Background(), state, harborExample, InstallOptions{environ: launched})
	if err != nil {
		t.Fatal(err)
	}
	if record.ID != "example.harbor" || len(record.Command) != 0 || record.Program != "" || len(record.Tools) != 0 {
		t.Fatalf("record = %+v", record)
	}
	if _, err := os.Stat(filepath.Join(Root(state), record.ID, "data")); !os.IsNotExist(err) {
		t.Fatalf("install made a data directory for a plugin with no runtime: %v", err)
	}

	host, err := Load(state)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if host.Running() != 0 || len(host.Tools()) != 0 || len(host.Problems) != 0 {
		t.Fatalf("running %d, tools %v, problems %v", host.Running(), host.Tools(), host.Problems)
	}

	// Publish the contributions the way the service does.
	byPoint, err := record.Contributions(state)
	if err != nil {
		t.Fatal(err)
	}
	registry := contributions.New()
	if _, err := registry.Put(contributions.Owner{ID: record.ID, Version: record.Version}, byPoint); err != nil {
		t.Fatal(err)
	}
	if problems := registry.Problems(record.ID); len(problems) != 0 {
		t.Fatalf("problems = %+v", problems)
	}
	published := map[string][]json.RawMessage{}
	for _, c := range registry.Snapshot().Contributions {
		if c.Owner != record.ID || c.OwnerVersion != "1.0.0" || c.System {
			t.Fatalf("contribution = %+v", c)
		}
		published[c.Point] = append(published[c.Point], c.Value)
	}
	if len(published) != 2 || len(published["themes"]) != 1 || len(published["layouts"]) != 2 {
		t.Fatalf("published points = %v", published)
	}
	var theme struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Tokens struct {
			Name     string            `json:"name"`
			Material map[string]any    `json:"material"`
			Color    map[string]string `json:"color"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(published["themes"][0], &theme); err != nil || theme.ID != "example.harbor" || theme.Title != "Harbor" ||
		theme.Tokens.Name != "Harbor" || theme.Tokens.Material["window"] != "opaque" || theme.Tokens.Color["focus"] == "" {
		t.Fatalf("themes entry = %s, %v", published["themes"][0], err)
	}
	var layout map[string]string
	if err := json.Unmarshal(published["layouts"][0], &layout); err != nil || layout["id"] != "example.harbor.compact" ||
		layout["template"] != "mode-rail" || layout["density"] != "compact" {
		t.Fatalf("layouts entry = %s, %v", published["layouts"][0], err)
	}
	// The declarative layout is published with its template file's contents.
	var deck pluginapi.Layout
	if err := json.Unmarshal(published["layouts"][1], &deck); err != nil || deck.ID != "example.harbor.deck" || deck.Template != "" ||
		deck.TemplateFile != "layouts/deck.json" || deck.Arrangement == nil || len(deck.Arrangement.Columns) != 2 {
		t.Fatalf("layouts entry = %s, %v", published["layouts"][1], err)
	}
	if err := checkArrangement(*deck.Arrangement); err != nil {
		t.Fatal(err)
	}

	if _, err := Remove(state, record.ID); err != nil {
		t.Fatal(err)
	}
	if installed, err := List(state); err != nil || len(installed) != 0 {
		t.Fatalf("after remove: %+v, %v", installed, err)
	}
}

// Every Harbor ink meets 4.5:1 on every fill it is drawn on
// (design/system/DESIGN-SYSTEM.md, legibility checks).
func TestHarborExampleTextContrast(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(harborExample, "themes", "harbor.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tokens struct {
		Color    map[string]string `json:"color"`
		Contrast map[string]string `json:"contrast"`
		Surface  map[string]any    `json:"surface"`
	}
	if err := json.Unmarshal(raw, &tokens); err != nil {
		t.Fatal(err)
	}
	roles := map[string]string{}
	for _, group := range []map[string]string{tokens.Color, tokens.Contrast} {
		for k, v := range group {
			roles[k] = v
		}
	}
	for k, v := range tokens.Surface {
		if s, ok := v.(string); ok {
			roles[k] = s
		}
	}
	window := resolveColor(t, roles, roles["window"], nil)
	pairs := map[string][]string{
		"window":        {"foreground", "secondary", "strongSecondary", "softInk", "quietInk", "controlInk", "focus", "working", "attention", "failure", "live"},
		"panel":         {"foreground", "secondary", "strongSecondary", "softInk", "quietInk", "focus", "working", "attention", "failure", "live"},
		"well":          {"foreground", "secondary", "softInk", "quietInk", "focus", "working", "attention", "failure", "live"},
		"selection":     {"foreground", "secondary", "softInk", "quietInk", "focus", "working", "attention", "failure", "live"},
		"controlFill":   {"controlInk", "quietInk"},
		"primaryFill":   {"onAccent"},
		"highlightFill": {"highlightInk"},
		"attentionFill": {"foreground", "attention"},
	}
	fills := make([]string, 0, len(pairs))
	for fill := range pairs {
		fills = append(fills, fill)
	}
	slices.Sort(fills)
	for _, fill := range fills {
		background := resolveColor(t, roles, roles[fill], window)
		for _, ink := range pairs[fill] {
			if ratio := contrastRatio(resolveColor(t, roles, roles[ink], background), background); ratio < 4.5 {
				t.Errorf("%s on %s is %.2f:1, below 4.5:1", ink, fill, ratio)
			}
		}
	}
}

// resolveColor reads #RRGGBB, a role name, and an @opacity suffix, compositing
// a translucent color over base.
func resolveColor(t *testing.T, roles map[string]string, value string, base []float64) []float64 {
	t.Helper()
	for depth := 0; depth < 8; depth++ {
		name, opacity, translucent := strings.Cut(value, "@")
		if !strings.HasPrefix(name, "#") {
			next, ok := roles[name]
			if !ok {
				t.Fatalf("unknown color role %q", name)
			}
			if translucent {
				next = strings.Split(next, "@")[0] + "@" + opacity
			}
			value = next
			continue
		}
		rgb := make([]float64, 3)
		for i := range rgb {
			n, err := strconv.ParseUint(name[1+2*i:3+2*i], 16, 8)
			if err != nil {
				t.Fatalf("color %q: %v", value, err)
			}
			rgb[i] = float64(n) / 255
		}
		if translucent {
			alpha, err := strconv.ParseFloat(opacity, 64)
			if err != nil || base == nil {
				t.Fatalf("color %q needs an opaque base", value)
			}
			for i := range rgb {
				rgb[i] = alpha*rgb[i] + (1-alpha)*base[i]
			}
		}
		return rgb
	}
	t.Fatalf("color %q refers too deeply", value)
	return nil
}

func contrastRatio(a, b []float64) float64 {
	luminance := func(c []float64) float64 {
		linear := func(x float64) float64 {
			if x <= 0.03928 {
				return x / 12.92
			}
			return math.Pow((x+0.055)/1.055, 2.4)
		}
		return 0.2126*linear(c[0]) + 0.7152*linear(c[1]) + 0.0722*linear(c[2])
	}
	la, lb := luminance(a), luminance(b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05)
}
