package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestClaudeConfiguredProfileUsesItsOwnCredentials(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	realDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(f.home, "work profile")
	if err := os.Symlink(realDir, config); err != nil {
		t.Fatal(err)
	}
	f.vars["CLAUDE_CONFIG_DIR"] = config
	e := entry(t, "claude")
	credential := filepath.Join(config, ".credentials.json")
	watched := f.env.WatchPaths(e)
	if !slices.Contains(watched, credential) || !slices.Contains(watched, filepath.Join(realDir, ".credentials.json")) ||
		slices.Contains(watched, filepath.Join(f.home, ".claude", ".credentials.json")) {
		t.Fatalf("watched Claude credential paths = %v", watched)
	}
	if variables := f.env.CommandEnv(entry(t, "qwen")); slices.Contains(variables, "CLAUDE_CONFIG_DIR="+config) {
		t.Fatal("unrelated harness inherited Claude's configuration")
	}

	f.outputs["claude auth status --json"] = `{"loggedIn":true}`
	run := f.env.Run
	f.env.Run = func(ctx context.Context, dir string, variables []string, argv ...string) ([]byte, int, error) {
		if !slices.Contains(variables, "CLAUDE_CONFIG_DIR="+config) {
			return nil, 1, errors.New("probe ignored the configured Claude directory")
		}
		return run(ctx, dir, variables, argv...)
	}
	m, watch := eventMonitor(t, f.env, e)
	first, updates := monitorSubscription(t, m)
	if first[0].Auth.State != SignedIn {
		t.Fatalf("initial profile status = %+v", first[0].Auth)
	}

	calls := f.callCount()
	f.advance(time.Minute)
	writeFixtureCredential(t, filepath.Join(f.home, ".claude", ".credentials.json"))
	wakeMonitor(watch.changes)
	expectNoMonitorFrame(t, updates)
	if got := f.callCount(); got != calls {
		t.Fatalf("editing the default profile ran %d extra commands", got-calls)
	}

	f.mu.Lock()
	f.outputs["claude auth status --json"] = `{"loggedIn":false}`
	f.mu.Unlock()
	writeFixtureCredential(t, credential)
	wakeMonitor(watch.changes)
	if status := receiveMonitorValue(t, updates)[0]; status.Auth.State != SignedOut || status.Changed != "auth" {
		t.Fatalf("custom credential change produced %+v", status.Auth)
	}

	f.mu.Lock()
	f.outputs["claude auth status --json"] = `{"loggedIn":true}`
	f.mu.Unlock()
	f.advance(time.Minute)
	watch.keychain.Store(true)
	wakeMonitor(watch.changes)
	if status := receiveMonitorValue(t, updates)[0]; status.Auth.State != SignedIn || status.Changed != "auth" {
		t.Fatalf("custom Keychain change produced %+v", status.Auth)
	}
}
