package harness

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallUsesOnlyMissingUnpinnedHarnesses(t *testing.T) {
	stopBeforeLaunch := errors.New("installer reached tmux")
	for _, test := range []struct {
		name      string
		id        string
		setup     func(*testing.T, *fixture, *Entry)
		available bool
		wantError error
	}{
		{
			name: "missing Claude", id: "claude", available: true, wantError: stopBeforeLaunch,
		},
		{
			name: "installed Claude", id: "claude", wantError: ErrAlreadyInstalled,
			setup: func(t *testing.T, f *fixture, _ *Entry) { f.install(t, "claude") },
		},
		{
			name: "installed app without CLI", id: "lmstudio", wantError: ErrAlreadyInstalled,
			setup: func(t *testing.T, _ *fixture, e *Entry) {
				app := filepath.Join(t.TempDir(), "Fixture.app")
				if err := os.Mkdir(app, 0o700); err != nil {
					t.Fatal(err)
				}
				e.Apps = []string{app}
				e.Install = []string{"npm", "install", "fixture"}
			},
		},
		{
			name: "missing explicit Claude executable", id: "claude", wantError: ErrNoCommand,
			setup: func(t *testing.T, f *fixture, _ *Entry) {
				f.vars["AGENT_COMMANDER_CLAUDE"] = filepath.Join(t.TempDir(), "missing")
			},
		},
		{
			name: "missing pinned Codex executable", id: "codex", wantError: ErrNoCommand,
			setup: func(t *testing.T, f *fixture, _ *Entry) {
				f.vars["AGENT_ACP_HARNESS_DIR"] = t.TempDir()
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			f.install(t, "npm")
			e := entry(t, test.id)
			if test.setup != nil {
				test.setup(t, f, &e)
			}
			m, err := newMonitor(t.TempDir(), f.env, []Entry{e})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(m.Close)
			m.sessions.tmux = func() (string, error) { return "", stopBeforeLaunch }
			if status := Check(t.Context(), f.env, e, Settings{}); status.Install.Available != test.available {
				t.Fatalf("install action = %+v, available want %t", status.Install, test.available)
			}
			if _, err := m.Install(t.Context(), e.ID); !errors.Is(err, test.wantError) {
				t.Fatalf("install error = %v, want %v", err, test.wantError)
			}
		})
	}
}
