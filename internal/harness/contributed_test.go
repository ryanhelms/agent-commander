package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func contributedEntry(t *testing.T, adapter string) Entry {
	t.Helper()
	return Entry{ID: "acme.echo.agent", Name: "Echo", Kind: "agent", Group: "open_source", Managed: true,
		Binaries: []string{"echo-cli"}, Models: []string{"echo-small"},
		Contribution: &Contribution{Plugin: "acme.echo", PluginVersion: "1.0.0", Accent: "#2DD4BF", Adapter: adapter, AdapterName: "bin/echo-acp"}}
}

func TestContributedHarnessIsListedAndWithdrawn(t *testing.T) {
	f := newFixture(t)
	f.install(t, "qwen")
	adapter := filepath.Join(t.TempDir(), "echo-acp")
	if err := os.WriteFile(adapter, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := newMonitor(t.TempDir(), f.env, []Entry{entry(t, "qwen")})
	if err != nil {
		t.Fatal(err)
	}
	m.interval = 20 * time.Millisecond
	defer m.Close()
	m.SetRunCheck(func(id string) error { return nil })
	m.SetContributed([]Entry{contributedEntry(t, adapter)})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, frames, done, err := m.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if len(first) != 2 || first[1].ID != "acme.echo.agent" {
		t.Fatalf("first = %+v", first)
	}
	got := first[1]
	// Its CLI is absent, so it lists under Available; the adapter it ships
	// is present, and nothing stands in the way of a run.
	if got.Installed || !got.ACP.Installed || got.ACP.Mode != "acp" || got.RunBlocker != "" || got.Auth.State != NotInstalled ||
		got.Plugin != "acme.echo" || got.PluginVersion != "1.0.0" || got.Accent != "#2DD4BF" || !got.Managed ||
		got.Install.Available || got.Login.Available {
		t.Fatalf("contributed status = %+v", got)
	}
	if f.callCount() != 1 { // qwen's version probe only
		t.Fatalf("the monitor ran commands for a contributed harness: %v", f.calls)
	}
	if _, err := m.UpdateSettings(ctx, "acme.echo.agent", Settings{Enabled: true, DefaultModel: "echo-small"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpdateSettings(ctx, "acme.echo.agent", Settings{Enabled: true, DefaultModel: "opus"}); err == nil {
		t.Fatal("a model the harness does not offer was accepted")
	}
	for _, start := range []func(context.Context, string) (Attachment, error){m.Login, m.Install} {
		if _, err := start(ctx, "acme.echo.agent"); !errors.Is(err, ErrNoCommand) {
			t.Fatalf("a contributed harness started a command: %v", err)
		}
	}
	drain(frames)

	m.SetContributed(nil)
	select {
	case frame := <-frames:
		if len(frame) != 1 || frame[0].ID != "qwen" {
			t.Fatalf("frame after withdrawal = %+v", frame)
		}
	case <-ctx.Done():
		t.Fatal("no frame after the plugin withdrew its harness")
	}
	if _, err := m.Check(ctx, "acme.echo.agent"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("a withdrawn harness is still checked: %v", err)
	}
}

func TestContributedEntriesNeverReplaceTheCatalog(t *testing.T) {
	f := newFixture(t)
	m, err := newMonitor(t.TempDir(), f.env, []Entry{entry(t, "claude")})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	impostor := contributedEntry(t, "")
	impostor.ID = "claude"
	plain := contributedEntry(t, "")
	plain.Contribution = nil
	m.SetContributed([]Entry{impostor, plain})
	list, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "Claude Code" || list[0].Plugin != "" {
		t.Fatalf("list = %+v", list)
	}
}

func drain(frames <-chan []Status) {
	for {
		select {
		case <-frames:
		default:
			return
		}
	}
}
