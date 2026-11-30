package plugins

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pluginapi "agentcommander/plugin-api"
)

// panelRecord is a record with one web panel and one declarative page, its
// version directory written under stateDir.
func panelRecord(t *testing.T, stateDir string) Record {
	t.Helper()
	record := Record{
		ID: "fixture.panel", Version: "1.0.0",
		Capabilities: &pluginapi.ManifestV2Capabilities{UI: []pluginapi.ManifestV2CapabilitiesUI{"page", "panel"}},
		Contributes: &pluginapi.ManifestV2Contributes{
			Pages: []pluginapi.Page{
				{ID: "fixture.panel.lines", Title: "Lines", Kind: pluginapi.PageKindPanel, Entry: "panel/index.html"},
				{ID: "fixture.panel.feed", Title: "Feed", Kind: pluginapi.PageKindDeclarative, Source: "feed.json"},
			},
			Commands: []pluginapi.Command{
				{ID: "fixture.panel.status", Title: "Status"},
				{ID: "fixture.panel.show", Title: "Show", Opens: "fixture.panel.place"},
			},
		},
	}
	dir := record.Dir(stateDir)
	for name, size := range map[string]int{
		"panel/index.html": 10, "panel/exact.bin": MaxPanelFileBytes, "panel/large.bin": MaxPanelFileBytes + 1,
	} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), bytes.Repeat([]byte("x"), size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(stateDir, "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "panel", "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("..", filepath.Join(dir, "panel", "up")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("index.html", filepath.Join(dir, "panel", "inside.html")); err != nil {
		t.Fatal(err)
	}
	return record
}

func TestPanelFileServesOnlyRegularFilesInsideThePackage(t *testing.T) {
	stateDir := t.TempDir()
	record := panelRecord(t, stateDir)
	h := NewHost(stateDir)
	t.Cleanup(h.Close)
	split := func(p string) []string { return strings.Split(p, "/") }

	for _, p := range []string{"panel/index.html", "panel/inside.html"} {
		if data, err := h.PanelFile(record, "fixture.panel.lines", split(p)); err != nil || len(data) != 10 {
			t.Fatalf("%s: %d bytes, %v", p, len(data), err)
		}
	}
	if data, err := h.PanelFile(record, "fixture.panel.lines", split("panel/exact.bin")); err != nil || len(data) != MaxPanelFileBytes {
		t.Fatalf("a file of exactly 4 MiB: %d bytes, %v", len(data), err)
	}
	for name, segments := range map[string][]string{
		"no path":                 nil,
		"a missing file":          split("panel/missing.html"),
		"a directory":             {"panel"},
		"a file over 4 MiB":       split("panel/large.bin"),
		"a dot-dot segment":       {"panel", "..", "..", "outside.txt"},
		"a dot segment":           {".", "panel", "index.html"},
		"an empty segment":        {"panel", "", "index.html"},
		"a slash in a segment":    {"panel/index.html"},
		"a backslash":             {"panel\\index.html"},
		"a NUL":                   {"panel", "index.html\x00"},
		"a link out of the tree":  split("panel/escape.txt"),
		"a link to a parent dir":  split("panel/up/up/outside.txt"),
		"the version's parent":    {"..", "1.0.0", "panel", "index.html"},
		"an absolute-looking one": {"", "etc", "hosts"},
	} {
		if _, err := h.PanelFile(record, "fixture.panel.lines", segments); !errors.Is(err, ErrNoPanelFile) {
			t.Errorf("%s: %v, want ErrNoPanelFile", name, err)
		}
	}

	// The page must be a panel of this plugin.
	for _, page := range []string{"fixture.panel.feed", "fixture.panel.none", "other.panel.lines"} {
		if _, err := h.PanelFile(record, page, split("panel/index.html")); !errors.Is(err, ErrNoPanel) {
			t.Errorf("page %s: %v, want ErrNoPanel", page, err)
		}
	}
	// The plugin must declare capabilities.ui "panel", and the person must
	// have consented to it.
	undeclared := record
	undeclared.Capabilities = &pluginapi.ManifestV2Capabilities{UI: []pluginapi.ManifestV2CapabilitiesUI{"page"}}
	unconsented := record
	unconsented.Consent = &Consent{Capabilities: []ConsentItem{{Kind: ConsentUI, Value: CapabilityPage}}}
	consented := record
	consented.Consent = &Consent{Capabilities: []ConsentItem{{Kind: ConsentUI, Value: CapabilityPanel}}}
	for name, r := range map[string]Record{"undeclared": undeclared, "unconsented": unconsented} {
		if _, err := h.PanelFile(r, "fixture.panel.lines", split("panel/index.html")); !errors.Is(err, ErrPanelCapability) {
			t.Errorf("%s: %v, want ErrPanelCapability", name, err)
		}
		if _, err := h.PanelCommand(context.Background(), r, "fixture.panel.lines", "fixture.panel.status", nil); !errors.Is(err, ErrPanelCapability) {
			t.Errorf("%s command: %v, want ErrPanelCapability", name, err)
		}
	}
	if _, err := h.PanelFile(consented, "fixture.panel.lines", split("panel/index.html")); err != nil {
		t.Errorf("a recorded consent to the panel: %v", err)
	}
}

func TestPanelCommandsAreThePluginsOwnDeclaredCommands(t *testing.T) {
	stateDir := t.TempDir()
	record := panelRecord(t, stateDir)
	h := NewHost(stateDir)
	t.Cleanup(h.Close)
	for _, command := range []string{"fixture.panel.show", "fixture.panel.push", "other.plugin.status", ""} {
		if _, err := h.PanelCommand(context.Background(), record, "fixture.panel.lines", command, nil); !errors.Is(err, ErrPanelCommand) {
			t.Errorf("command %q: %v, want ErrPanelCommand", command, err)
		}
	}
	// A declared command on a record with no process is not bound.
	if _, err := h.PanelCommand(context.Background(), record, "fixture.panel.lines", "fixture.panel.status", nil); !errors.Is(err, ErrPageNotBound) {
		t.Errorf("no process: %v, want ErrPageNotBound", err)
	}
	// The declarative page methods still refuse a panel, so the device
	// routes, which use them, never reach one.
	if _, err := h.PageCommand(context.Background(), record, "fixture.panel.lines", "fixture.panel.status", nil); !errors.Is(err, ErrNoPage) {
		t.Errorf("PageCommand on a panel: %v, want ErrNoPage", err)
	}
	if _, err := h.PanelCommand(context.Background(), record, "fixture.panel.feed", "fixture.panel.status", nil); !errors.Is(err, ErrNoPanel) {
		t.Errorf("PanelCommand on a declarative page: %v, want ErrNoPanel", err)
	}

	withRuntime := record
	withRuntime.Command = []string{"bin/server"}
	withRuntime.Contributes = &pluginapi.ManifestV2Contributes{Pages: record.Contributes.Pages[:1], Commands: record.Contributes.Commands}
	if !withRuntime.answersPanels() || !withRuntime.needsProcess() || withRuntime.servesPages() {
		t.Error("a panel plugin with a runtime and a plugin command needs a process and no page hub")
	}
	noCommands := withRuntime
	noCommands.Contributes = &pluginapi.ManifestV2Contributes{Pages: record.Contributes.Pages[:1]}
	if noCommands.answersPanels() {
		t.Error("a panel with no command sent to the plugin needs no process for it")
	}
}
