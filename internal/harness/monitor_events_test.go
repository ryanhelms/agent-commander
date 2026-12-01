package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

type fixtureStatusWatcher struct {
	changes  chan struct{}
	paths    chan []string
	closed   chan struct{}
	keychain atomic.Bool
}

func newFixtureStatusWatcher() *fixtureStatusWatcher {
	return &fixtureStatusWatcher{changes: make(chan struct{}, 1), paths: make(chan []string, 16), closed: make(chan struct{})}
}

func (w *fixtureStatusWatcher) SetPaths(paths []string) error {
	w.paths <- slices.Clone(paths)
	return nil
}

func (w *fixtureStatusWatcher) Changes() <-chan struct{} { return w.changes }
func (w *fixtureStatusWatcher) TakeKeychainChange() bool { return w.keychain.Swap(false) }
func (w *fixtureStatusWatcher) Close()                   { close(w.closed) }

func eventMonitor(t *testing.T, env Env, entries ...Entry) (*Monitor, *fixtureStatusWatcher) {
	t.Helper()
	m, err := newMonitor(t.TempDir(), env, entries)
	if err != nil {
		t.Fatal(err)
	}
	w := newFixtureStatusWatcher()
	m.newWatcher = func() (statusChangeWatcher, error) { return w, nil }
	m.interval = 5 * time.Millisecond
	t.Cleanup(m.Close)
	return m, w
}

func monitorSubscription(t *testing.T, m *Monitor) ([]Status, <-chan []Status) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	first, changes, done, err := m.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(done)
	return first, changes
}

func receiveMonitorValue[T any](t *testing.T, events <-chan T) T {
	t.Helper()
	select {
	case v := <-events:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for harness monitor")
		var zero T
		return zero
	}
}

func expectNoMonitorFrame(t *testing.T, changes <-chan []Status) {
	t.Helper()
	select {
	case status := <-changes:
		t.Fatalf("unexpected harness update: %+v", status)
	case <-time.After(75 * time.Millisecond):
	}
}

func writeFixtureCredential(t *testing.T, path string) {
	t.Helper()
	staged := filepath.Join(t.TempDir(), "staged")
	if err := os.WriteFile(staged, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staged, path); err != nil {
		t.Fatal(err)
	}
}

func TestMonitorColdSettingsProbesOnlyRequestedHarness(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	f.install(t, "gemini")
	f.outputs["claude --version"] = "2.1.332"
	f.outputs["claude auth status --json"] = `{"loggedIn":true}`
	originalRun := f.env.Run
	unrelated := make(chan struct{}, 1)
	f.env.Run = func(ctx context.Context, dir string, env []string, argv ...string) ([]byte, int, error) {
		if filepath.Base(argv[0]) == "gemini" {
			wakeMonitor(unrelated)
			<-ctx.Done()
			return nil, -1, ctx.Err()
		}
		return originalRun(ctx, dir, env, argv...)
	}
	m, _ := eventMonitor(t, f.env, entry(t, "claude"), entry(t, "gemini"))
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	want := Settings{Enabled: false, DefaultModel: "sonnet"}
	got, err := m.UpdateSettings(ctx, "claude", want)
	if err != nil || got.ID != "claude" || !got.Installed || got.Version != "2.1.332" ||
		got.Auth.State != SignedIn || got.Settings != want || m.LaunchSettings("claude") != want {
		t.Fatalf("cold settings returned %+v, %v", got, err)
	}
	select {
	case <-unrelated:
		t.Fatal("a cold settings request started an unrelated harness probe")
	default:
	}
}

func TestMonitorSettingsWaitOnlyForTargetDuringInitialList(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	f.install(t, "gemini")
	f.outputs["claude --version"] = "2.1.332"
	f.outputs["claude auth status --json"] = `{"loggedIn":true}`
	claudeStarted, geminiStarted := make(chan struct{}, 1), make(chan struct{}, 1)
	releaseClaude, releaseGemini := make(chan struct{}), make(chan struct{})
	var claudeChecks atomic.Int32
	originalRun := f.env.Run
	f.env.Run = func(ctx context.Context, dir string, env []string, argv ...string) ([]byte, int, error) {
		var gate <-chan struct{}
		switch {
		case filepath.Base(argv[0]) == "gemini":
			wakeMonitor(geminiStarted)
			gate = releaseGemini
		case filepath.Base(argv[0]) == "claude" && len(argv) > 1 && argv[1] == "--version":
			claudeChecks.Add(1)
			wakeMonitor(claudeStarted)
			gate = releaseClaude
		}
		if gate != nil {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, -1, ctx.Err()
			}
		}
		return originalRun(ctx, dir, env, argv...)
	}
	m, _ := eventMonitor(t, f.env, entry(t, "claude"), entry(t, "gemini"))
	m.Start()
	receiveMonitorValue(t, claudeStarted)
	receiveMonitorValue(t, geminiStarted)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	type outcome struct {
		status Status
		err    error
	}
	update := func(settings Settings) <-chan outcome {
		response := make(chan outcome, 1)
		go func() {
			status, err := m.UpdateSettings(ctx, "claude", settings)
			response <- outcome{status, err}
		}()
		// The launch gate changes before the target probe can return its status.
		for m.LaunchSettings("claude") != settings {
			select {
			case <-ctx.Done():
				t.Fatal("saving settings waited for the running probe")
			case <-time.After(time.Millisecond):
			}
		}
		return response
	}
	firstResponse := update(Settings{Enabled: true, DefaultModel: "sonnet"})
	want := Settings{Enabled: false, DefaultModel: "haiku"}
	secondResponse := update(want)
	close(releaseClaude)
	for _, response := range []<-chan outcome{firstResponse, secondResponse} {
		got := receiveMonitorValue(t, response)
		if got.err != nil || got.status.Settings != want || got.status.Auth.State != SignedIn {
			t.Fatalf("settings waited for the unrelated probe or returned a stale or incomplete status: %+v", got)
		}
	}
	select {
	case <-m.ready:
		t.Fatal("the initial catalog was marked ready before the unrelated probe finished")
	default:
	}
	close(releaseGemini)
	first, _ := monitorSubscription(t, m)
	if len(first) != 2 || first[0].Settings != want || claudeChecks.Load() != 1 {
		t.Fatalf("initial snapshot lost settings or duplicated the probe: %+v, checks=%d", first, claudeChecks.Load())
	}
}

func TestMonitorColdSettingsCancelBeforeAndAfterSave(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	started := make(chan struct{}, 1)
	originalRun := f.env.Run
	f.env.Run = func(ctx context.Context, dir string, env []string, argv ...string) ([]byte, int, error) {
		if filepath.Base(argv[0]) == "claude" {
			wakeMonitor(started)
			<-ctx.Done()
			return nil, -1, ctx.Err()
		}
		return originalRun(ctx, dir, env, argv...)
	}
	m, _ := eventMonitor(t, f.env, entry(t, "claude"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	want := Settings{Enabled: false, DefaultModel: "sonnet"}
	if _, err := m.UpdateSettings(ctx, "claude", want); !errors.Is(err, context.Canceled) || !m.LaunchSettings("claude").Enabled {
		t.Fatalf("canceled request saved settings: %+v, %v", m.LaunchSettings("claude"), err)
	}

	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := m.UpdateSettings(ctx, "claude", want)
		done <- err
	}()
	receiveMonitorValue(t, started)
	cancel()
	if err := receiveMonitorValue(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting on the probe ignored cancellation: %v", err)
	}
	reopened, err := newMonitor(filepath.Dir(m.settingsPath), f.env, []Entry{entry(t, "claude")})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := reopened.LaunchSettings("claude"); got != want {
		t.Fatalf("request cancellation undid the durable settings: %+v", got)
	}
}

func TestMonitorExplicitCheckDoesNotWaitForUnrelatedStartup(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	f.install(t, "gemini")
	f.outputs["claude --version"] = "2.1.332"
	f.outputs["claude auth status --json"] = `{"loggedIn":false}`
	geminiStarted := make(chan struct{}, 1)
	releaseGemini := make(chan struct{})
	originalRun := f.env.Run
	f.env.Run = func(ctx context.Context, dir string, env []string, argv ...string) ([]byte, int, error) {
		if filepath.Base(argv[0]) == "gemini" {
			wakeMonitor(geminiStarted)
			select {
			case <-releaseGemini:
			case <-ctx.Done():
				return nil, -1, ctx.Err()
			}
		}
		return originalRun(ctx, dir, env, argv...)
	}
	m, _ := eventMonitor(t, f.env, entry(t, "claude"), entry(t, "gemini"))
	m.Start()
	receiveMonitorValue(t, geminiStarted)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	first, err := m.Check(ctx, "claude")
	if err != nil || first.Auth.State != SignedOut || first.Version != "2.1.332" {
		t.Fatalf("explicit status during startup = %+v, %v", first, err)
	}

	f.mu.Lock()
	f.outputs["claude auth status --json"] = `{"loggedIn":true}`
	f.mu.Unlock()
	f.advance(time.Minute)
	second, err := m.Check(ctx, "claude")
	if err != nil || second.Auth.State != SignedIn || !second.CheckedAt.After(first.CheckedAt) {
		t.Fatalf("repeated explicit check returned a cached status: %+v, %v", second, err)
	}
	select {
	case <-m.ready:
		t.Fatal("the whole catalog was marked ready before Gemini finished")
	default:
	}
	close(releaseGemini)
	list, frames := monitorSubscription(t, m)
	if len(list) != 2 || !reflect.DeepEqual(list[0], second) {
		t.Fatalf("initial snapshot failed to include the explicit check: %+v", list)
	}
	f.advance(time.Minute)
	last, err := m.Check(t.Context(), "claude")
	if err != nil || !last.CheckedAt.After(second.CheckedAt) {
		t.Fatalf("unchanged result did not advance its check time: %+v, %v", last, err)
	}
	expectNoMonitorFrame(t, frames)
}

type probeWaitContext struct {
	context.Context
	waiting chan struct{}
}

func (ctx probeWaitContext) Done() <-chan struct{} {
	wakeMonitor(ctx.waiting)
	return ctx.Context.Done()
}

func TestMonitorExplicitCheckCoalescesAndCancelsIndependently(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	f.outputs["claude --version"] = "2.1.332"
	f.outputs["claude auth status --json"] = `{"loggedIn":true}`
	started, release := make(chan struct{}, 1), make(chan struct{})
	var probes atomic.Int32
	originalRun := f.env.Run
	f.env.Run = func(ctx context.Context, dir string, env []string, argv ...string) ([]byte, int, error) {
		if filepath.Base(argv[0]) == "claude" && len(argv) > 1 && argv[1] == "--version" {
			probes.Add(1)
			wakeMonitor(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, -1, ctx.Err()
			}
		}
		return originalRun(ctx, dir, env, argv...)
	}
	m, _ := eventMonitor(t, f.env, entry(t, "claude"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := make(chan error, 1)
	go func() {
		_, err := m.Check(ctx, "claude")
		first <- err
	}()
	receiveMonitorValue(t, started)
	type outcome struct {
		status Status
		err    error
	}
	second := make(chan outcome, 1)
	waiting := make(chan struct{}, 1)
	go func() {
		status, err := m.Check(probeWaitContext{Context: t.Context(), waiting: waiting}, "claude")
		second <- outcome{status, err}
	}()
	receiveMonitorValue(t, waiting)
	cancel()
	if err := receiveMonitorValue(t, first); !errors.Is(err, context.Canceled) {
		t.Fatalf("the first request did not cancel its wait: %v", err)
	}
	close(release)
	if got := receiveMonitorValue(t, second); got.err != nil || got.status.Auth.State != SignedIn || probes.Load() != 1 {
		t.Fatalf("the second request did not share the probe: %+v, probes=%d", got, probes.Load())
	}
}

func TestMonitorStatusEventsReprobeOnlyDirtyHarness(t *testing.T) {
	f := newFixture(t)
	f.install(t, "qwen")
	f.install(t, "gemini")
	m, w := eventMonitor(t, f.env, entry(t, "qwen"), entry(t, "gemini"))
	first, changes := monitorSubscription(t, m)
	if first[0].Auth.State != SignedOut {
		t.Fatalf("first status = %+v", first[0])
	}
	initialPaths := receiveMonitorValue(t, w.paths)
	if !slices.Contains(initialPaths, f.bin) || !slices.Contains(initialPaths, f.home) {
		t.Fatalf("missing PATH or nearest existing credential ancestor: %v", initialPaths)
	}
	initialCalls := f.callCount()
	f.advance(time.Minute)
	path := filepath.Join(f.home, ".qwen", "oauth_creds.json")
	writeFixtureCredential(t, path)
	expectNoMonitorFrame(t, changes)
	if f.callCount() != initialCalls {
		t.Fatal("the monitor ran commands before receiving a notification")
	}
	for range 10 {
		wakeMonitor(w.changes)
	}
	updated := receiveMonitorValue(t, changes)
	if updated[0].Auth.State != SignedIn || updated[0].Changed != "auth" || updated[1].Changed != "" {
		t.Fatalf("changed status = %+v", updated)
	}
	if got := receiveMonitorValue(t, w.paths); !slices.Contains(got, filepath.Dir(path)) {
		t.Fatalf("new credential directory isn't watched: %v", got)
	}
	expectNoMonitorFrame(t, changes)
	if f.callCount() != initialCalls+1 {
		t.Fatal("repeated notifications probed an unchanged harness")
	}
	f.advance(time.Minute)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	wakeMonitor(w.changes)
	if signedOut := receiveMonitorValue(t, changes); signedOut[0].Auth.State != SignedOut {
		t.Fatalf("sign-out status = %+v", signedOut)
	}
	f.advance(time.Minute)
	expectNoMonitorFrame(t, changes)
	if f.callCount() != initialCalls+2 {
		t.Fatal("signed-out harness ran again without a notification")
	}
}

func TestMonitorStatusDebounceFlushesWithoutAnotherEvent(t *testing.T) {
	f := newFixture(t)
	f.install(t, "qwen")
	m, w := eventMonitor(t, f.env, entry(t, "qwen"))
	_, changes := monitorSubscription(t, m)
	initialCalls := f.callCount()
	f.advance(minSpacing - 150*time.Millisecond)
	writeFixtureCredential(t, filepath.Join(f.home, ".qwen", "oauth_creds.json"))
	wakeMonitor(w.changes)
	expectNoMonitorFrame(t, changes)
	if f.callCount() != initialCalls {
		t.Fatal("probe ran inside the minimum spacing window")
	}
	f.advance(150 * time.Millisecond)
	if updated := receiveMonitorValue(t, changes); updated[0].Auth.State != SignedIn {
		t.Fatalf("deadline status = %+v", updated)
	}
}

func TestMonitorStatusWatchesPATHInstallAndRemoval(t *testing.T) {
	f := newFixture(t)
	m, w := eventMonitor(t, f.env, entry(t, "qwen"))
	first, changes := monitorSubscription(t, m)
	if first[0].Installed {
		t.Fatalf("first status = %+v", first[0])
	}
	f.advance(time.Minute)
	f.install(t, "qwen")
	wakeMonitor(w.changes)
	if got := receiveMonitorValue(t, changes); !got[0].Installed || got[0].Changed != "installed" {
		t.Fatalf("installation status = %+v", got)
	}
	f.advance(time.Minute)
	if err := os.Remove(filepath.Join(f.bin, "qwen")); err != nil {
		t.Fatal(err)
	}
	wakeMonitor(w.changes)
	if got := receiveMonitorValue(t, changes); got[0].Installed || got[0].Changed != "installed" {
		t.Fatalf("removal status = %+v", got)
	}
}

func TestMonitorStatusNoticesAtomicReplacementWithIdenticalMetadata(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	path := filepath.Join(f.home, ".claude", ".credentials.json")
	writeFixtureCredential(t, path)
	if err := os.Chtimes(path, f.now, f.now); err != nil {
		t.Fatal(err)
	}
	f.outputs["claude auth status --json"] = `{"loggedIn":false}`
	m, w := eventMonitor(t, f.env, entry(t, "claude"))
	_, changes := monitorSubscription(t, m)
	old, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(t.TempDir(), "replacement")
	if err := os.WriteFile(replacement, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	next, err := os.Stat(path)
	if err != nil || os.SameFile(old, next) || statPrint(old) != statPrint(next) {
		t.Fatalf("fixture did not replace the credential while preserving metadata: %v", err)
	}
	f.advance(time.Minute)
	f.mu.Lock()
	f.outputs["claude auth status --json"] = `{"loggedIn":true}`
	f.mu.Unlock()
	wakeMonitor(w.changes)
	if updated := receiveMonitorValue(t, changes); updated[0].Auth.State != SignedIn {
		t.Fatalf("atomic replacement status = %+v", updated)
	}
}

func TestMonitorFingerprintIgnoresCodexAppServerProfileWrites(t *testing.T) {
	f := newFixture(t)
	f.install(t, "codex")
	root := filepath.Join(f.home, "real-profile")
	profile := filepath.Join(f.home, "profile-link")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, profile); err != nil {
		t.Fatal(err)
	}
	f.vars["AGENT_COMMANDER_CODEX_PROFILE"] = profile
	codex := entry(t, "codex")
	m, _ := eventMonitor(t, f.env, codex)

	first := m.fingerprint(codex)
	log := filepath.Join(root, "logs_2.sqlite")
	if err := os.WriteFile(log, []byte("created by account/read"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(root, f.now, f.now); err != nil {
		t.Fatal(err)
	}
	if !first.equal(m.fingerprint(codex)) {
		t.Fatal("creating an App Server log changed the credential fingerprint")
	}
	if err := os.WriteFile(log, []byte("updated by the next account/read"), 0600); err != nil {
		t.Fatal(err)
	}
	if !first.equal(m.fingerprint(codex)) {
		t.Fatal("updating an App Server log changed the credential fingerprint")
	}

	credential := filepath.Join(root, "auth.json")
	writeFixtureCredential(t, credential)
	signedIn := m.fingerprint(codex)
	if first.equal(signedIn) {
		t.Fatal("creating auth.json did not change the fingerprint")
	}
	old, err := os.Stat(credential)
	if err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(t.TempDir(), "replacement")
	if err := os.WriteFile(replacement, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, credential); err != nil {
		t.Fatal(err)
	}
	updated := m.fingerprint(codex)
	if signedIn.equal(updated) {
		t.Fatal("replacing auth.json with identical metadata did not change the fingerprint")
	}
	if err := os.Chmod(root, 0750); err != nil {
		t.Fatal(err)
	}
	invalid := m.fingerprint(codex)
	if updated.equal(invalid) || f.env.profileHome(codex) != "" {
		t.Fatal("losing profile privacy did not invalidate the fingerprint")
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	if !updated.equal(m.fingerprint(codex)) {
		t.Fatal("restoring the root mode did not recover the prior fingerprint")
	}

	moved := root + "-old"
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	missing := m.fingerprint(codex)
	if updated.equal(missing) || f.env.profileHome(codex) != "" {
		t.Fatal("a missing profile target did not invalidate the fingerprint")
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(moved, "auth.json"), credential); err != nil {
		t.Fatal(err)
	}
	if updated.equal(m.fingerprint(codex)) {
		t.Fatal("replacing the profile root with the same credential did not change the fingerprint")
	}
}

func TestMonitorStatusKeychainEventInvalidatesMetadataCache(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	f.install(t, "gemini")
	claude := entry(t, "claude")
	metadata := "security find-generic-password -s " + claude.KeychainService
	f.outputs[metadata] = `"mdat"=first`
	f.outputs["claude auth status --json"] = `{"loggedIn":false}`
	m, w := eventMonitor(t, f.env, claude, entry(t, "gemini"))
	first, changes := monitorSubscription(t, m)
	if first[0].Auth.State != SignedOut {
		t.Fatalf("first status = %+v", first[0])
	}
	initial := f.callCount()
	f.advance(time.Minute)
	f.mu.Lock()
	f.outputs[metadata] = `"mdat"=second`
	f.outputs["claude auth status --json"] = `{"loggedIn":true}`
	f.mu.Unlock()
	wakeMonitor(w.changes)
	expectNoMonitorFrame(t, changes)
	if f.callCount() != initial {
		t.Fatal("filesystem-only notification bypassed the cached Keychain metadata")
	}
	w.keychain.Store(true)
	wakeMonitor(w.changes)
	updated := receiveMonitorValue(t, changes)
	if updated[0].Auth.State != SignedIn || updated[1].Changed != "" || f.callCount() != initial+3 {
		t.Fatalf("Keychain event updated the wrong harness: %+v", updated)
	}
}

func TestMonitorStatusKeychainEventRechecksManagedCodexProfile(t *testing.T) {
	f := newFixture(t)
	f.install(t, "codex")
	f.install(t, "gemini")
	profile := filepath.Join(f.home, "managed-codex")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	f.vars["AGENT_COMMANDER_CODEX_PROFILE"] = profile
	canonical, err := filepath.EvalSymlinks(profile)
	if err != nil {
		t.Fatal(err)
	}
	const loginStatus = "codex login status"
	f.outputs[loginStatus] = "Logged in using ChatGPT"
	originalRun := f.env.Run
	f.env.Run = func(ctx context.Context, dir string, env []string, argv ...string) ([]byte, int, error) {
		if filepath.Base(argv[0]) == "codex" && slices.Equal(argv[1:], []string{"login", "status"}) &&
			(dir != canonical || !slices.Contains(env, "CODEX_HOME="+canonical)) {
			t.Errorf("Codex status did not use the managed profile")
		}
		return originalRun(ctx, dir, env, argv...)
	}
	m, w := eventMonitor(t, f.env, entry(t, "codex"), entry(t, "gemini"))
	first, changes := monitorSubscription(t, m)
	if first[0].Auth.State != SignedIn {
		t.Fatalf("first status = %+v", first[0])
	}
	initialCalls := f.callCount()
	f.advance(time.Minute)
	f.mu.Lock()
	f.outputs[loginStatus], f.codes[loginStatus] = "Not logged in", 1
	f.mu.Unlock()

	// A credential stored in the Keychain does not change auth.json. App
	// Server may also write logs while reading account metadata.
	if err := os.WriteFile(filepath.Join(profile, "logs_2.sqlite"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	wakeMonitor(w.changes)
	expectNoMonitorFrame(t, changes)
	if f.callCount() != initialCalls {
		t.Fatal("a filesystem-only wake probed credentials that did not change")
	}

	w.keychain.Store(true)
	wakeMonitor(w.changes)
	updated := receiveMonitorValue(t, changes)
	if updated[0].Auth.State != SignedOut || updated[0].Changed != "auth" ||
		updated[1].Changed != "" || f.callCount() != initialCalls+2 {
		t.Fatalf("Keychain wake did not publish just the managed Codex lapse: %+v", updated)
	}
}

func TestMonitorStatusClosedBeforeStartDoesNotRegisterWatcher(t *testing.T) {
	f := newFixture(t)
	m, _ := eventMonitor(t, f.env, entry(t, "qwen"))
	var started atomic.Bool
	m.newWatcher = func() (statusChangeWatcher, error) {
		started.Store(true)
		return nil, nil
	}
	m.Close()
	m.Start()
	m.Start()
	receiveMonitorValue(t, m.ready)
	if started.Load() {
		t.Fatal("a closed monitor started a watcher")
	}
}

func TestMonitorStatusExpiresWithoutFilesystemEvents(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	f.env.Now = time.Now
	expires := time.Now().Add(time.Second)
	f.outputs["claude auth status --json"] = fmt.Sprintf(`{"loggedIn":true,"loginExpiresAt":%q}`, expires.UTC().Format(time.RFC3339Nano))
	m, _ := eventMonitor(t, f.env, entry(t, "claude"))
	first, changes := monitorSubscription(t, m)
	if first[0].Auth.State != SignedIn {
		t.Fatalf("first status = %+v", first[0])
	}
	if updated := receiveMonitorValue(t, changes); updated[0].Auth.State != Expired || updated[0].Changed != "auth" {
		t.Fatalf("expiry status = %+v", updated)
	}
	expectNoMonitorFrame(t, changes)
}

func TestMonitorStatusReconfiguresContributionPathsAndClosesWatcher(t *testing.T) {
	f := newFixture(t)
	m, w := eventMonitor(t, f.env, entry(t, "qwen"))
	_, changes := monitorSubscription(t, m)
	initial := receiveMonitorValue(t, w.paths)
	adapter := filepath.Join(t.TempDir(), "adapter")
	if err := os.WriteFile(adapter, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	m.SetContributed([]Entry{contributedEntry(t, adapter)})
	if got := receiveMonitorValue(t, w.paths); !slices.Contains(got, filepath.Dir(adapter)) {
		t.Fatalf("contribution adapter path is not watched: %v", got)
	}
	if got := receiveMonitorValue(t, changes); len(got) != 2 || !got[1].ACP.Installed {
		t.Fatalf("contribution status = %+v", got)
	}
	m.SetContributed(nil)
	if got := receiveMonitorValue(t, w.paths); !slices.Equal(got, initial) {
		t.Fatalf("withdrawn contribution changed watch paths: %v", got)
	}
	m.Close()
	receiveMonitorValue(t, w.closed)
}

func TestMonitorStatusWatcherFailureKeepsExplicitCheckAndDisablesPolling(t *testing.T) {
	f := newFixture(t)
	f.install(t, "qwen")
	m, _ := eventMonitor(t, f.env, entry(t, "qwen"))
	m.newWatcher = func() (statusChangeWatcher, error) { return nil, errors.New("fixture unavailable") }
	_, changes := monitorSubscription(t, m)
	f.advance(time.Minute)
	writeFixtureCredential(t, filepath.Join(f.home, ".qwen", "oauth_creds.json"))
	expectNoMonitorFrame(t, changes)
	status, err := m.Check(t.Context(), "qwen")
	if err != nil || status.Auth.State != SignedIn {
		t.Fatalf("explicit check = %+v, %v", status, err)
	}
}

func TestMonitorStatusPartialWatcherFailurePreservesFilesystemEvents(t *testing.T) {
	f := newFixture(t)
	f.install(t, "qwen")
	m, w := eventMonitor(t, f.env, entry(t, "qwen"))
	m.newWatcher = func() (statusChangeWatcher, error) {
		return w, errors.New("fixture Keychain notifications unavailable")
	}
	_, changes := monitorSubscription(t, m)
	f.advance(time.Minute)
	writeFixtureCredential(t, filepath.Join(f.home, ".qwen", "oauth_creds.json"))
	expectNoMonitorFrame(t, changes)
	wakeMonitor(w.changes)
	if updated := receiveMonitorValue(t, changes); updated[0].Auth.State != SignedIn {
		t.Fatalf("partial watcher did not publish filesystem change: %+v", updated)
	}
}

func TestMonitorPublishesCodexSignInBeforeOptionalAccount(t *testing.T) {
	f := newFixture(t)
	profile := filepath.Join(f.home, "coordinator")
	if err := os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	f.vars["AGENT_COMMANDER_CODEX_PROFILE"] = profile
	f.codes["codex login status"] = 1
	f.outputs["codex login status"] = "Not logged in\n"
	script := `#!/bin/sh
IFS= read -r initialize || exit 1
printf '%s\n' '{"id":0,"result":{"userAgent":"fixture"}}'
IFS= read -r initialized || exit 1
IFS= read -r account || exit 1
while [ ! -f allow-account ]; do /bin/sleep .01; done
printf '%s\n' '{"id":1,"result":{"account":{"type":"chatgpt","email":"fixture@example.test","planType":"plus"}}}'
`
	if err := os.WriteFile(filepath.Join(f.bin, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	m, _ := eventMonitor(t, f.env, entry(t, "codex"))
	first, changes := monitorSubscription(t, m)
	if first[0].Auth.State != SignedOut {
		t.Fatalf("initial auth = %+v", first[0].Auth)
	}

	f.mu.Lock()
	f.codes["codex login status"] = 0
	f.outputs["codex login status"] = "Logged in using ChatGPT\n"
	f.mu.Unlock()
	f.advance(time.Minute)
	m.Recheck("codex")
	if auth := receiveMonitorValue(t, changes)[0].Auth; auth.State != SignedIn || auth.Account != "" {
		t.Fatalf("sign-in waited on or carried premature account metadata: %+v", auth)
	}
	if err := os.WriteFile(filepath.Join(profile, "allow-account"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if auth := receiveMonitorValue(t, changes)[0].Auth; auth.State != SignedIn ||
		auth.Account != "fixture@example.test" || auth.Plan != "plus" {
		t.Fatalf("enriched auth = %+v", auth)
	}

	f.mu.Lock()
	f.codes["codex login status"] = 1
	f.outputs["codex login status"] = "Not logged in\n"
	f.mu.Unlock()
	f.advance(time.Minute)
	m.Recheck("codex")
	if auth := receiveMonitorValue(t, changes)[0].Auth; auth.State != SignedOut ||
		auth.Account != "" || auth.Plan != "" {
		t.Fatalf("signed-out auth = %+v", auth)
	}

	// An explicit refresh can finish while an older account request is
	// pending. The old account result must not revive a signed-out status.
	if err := os.Remove(filepath.Join(profile, "allow-account")); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.codes["codex login status"] = 0
	f.outputs["codex login status"] = "Logged in using ChatGPT\n"
	f.mu.Unlock()
	f.advance(time.Minute)
	older := make(chan error, 1)
	go func() {
		_, err := m.Check(t.Context(), "codex")
		older <- err
	}()
	if auth := receiveMonitorValue(t, changes)[0].Auth; auth.State != SignedIn {
		t.Fatalf("second sign-in = %+v", auth)
	}
	f.mu.Lock()
	f.codes["codex login status"] = 1
	f.outputs["codex login status"] = "Not logged in\n"
	f.mu.Unlock()
	f.advance(time.Minute)
	if newer, err := m.Check(t.Context(), "codex"); err != nil || newer.Auth.State != SignedOut {
		t.Fatalf("newer sign-out = %+v, %v", newer.Auth, err)
	}
	if auth := receiveMonitorValue(t, changes)[0].Auth; auth.State != SignedOut {
		t.Fatalf("newer sign-out frame = %+v", auth)
	}
	if err := os.WriteFile(filepath.Join(profile, "allow-account"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := receiveMonitorValue(t, older); err != nil {
		t.Fatal(err)
	}
	expectNoMonitorFrame(t, changes)
}

func TestMonitorDiscardsCodexSignInFromReplacedProfile(t *testing.T) {
	f := newFixture(t)
	f.install(t, "codex")
	profile := testCodexProfile(t, f)
	f.codes["codex login status"] = 1
	f.outputs["codex login status"] = "Not logged in\n"
	run := f.env.Run
	var replaced atomic.Bool
	f.env.Run = func(ctx context.Context, dir string, env []string, argv ...string) ([]byte, int, error) {
		if slices.Equal(argv[1:], []string{"login", "status"}) && replaced.CompareAndSwap(false, true) {
			if err := os.Rename(profile, profile+"-previous"); err != nil {
				return nil, 0, err
			}
			if err := os.Mkdir(profile, 0700); err != nil {
				return nil, 0, err
			}
			return []byte("Logged in using ChatGPT\n"), 0, nil
		}
		return run(ctx, dir, env, argv...)
	}

	m, _ := eventMonitor(t, f.env, entry(t, "codex"))
	first, changes := monitorSubscription(t, m)
	if !replaced.Load() || first[0].Auth.State != Unknown {
		t.Fatalf("profile replacement during login returned %+v", first[0].Auth)
	}
	f.advance(minSpacing)
	wakeMonitor(m.statusChanged)
	if auth := receiveMonitorValue(t, changes)[0].Auth; auth.State != SignedOut {
		t.Fatalf("scheduled check after profile replacement returned %+v", auth)
	}
}

func TestMonitorDiscardsCodexAccountFromReplacedProfile(t *testing.T) {
	f := newFixture(t)
	profile := testCodexProfile(t, f)
	script := `#!/bin/sh
IFS= read -r initialize || exit 1
printf '%s\n' '{"id":0,"result":{}}'
IFS= read -r initialized || exit 1
IFS= read -r account || exit 1
: > account-started
while [ ! -f allow-account ]; do /bin/sleep .01; done
: > account-finished
printf '%s\n' '{"id":1,"result":{"account":{"type":"chatgpt","email":"old@example.test","planType":"plus"}}}'
`
	if err := os.WriteFile(filepath.Join(f.bin, "codex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	f.codes["codex login status"] = 1
	f.outputs["codex login status"] = "Not logged in\n"
	m, _ := eventMonitor(t, f.env, entry(t, "codex"))
	_, changes := monitorSubscription(t, m)

	f.mu.Lock()
	f.codes["codex login status"] = 0
	f.outputs["codex login status"] = "Logged in using ChatGPT\n"
	f.mu.Unlock()
	f.advance(time.Minute)
	checked := make(chan error, 1)
	go func() {
		_, err := m.Check(t.Context(), "codex")
		checked <- err
	}()
	if auth := receiveMonitorValue(t, changes)[0].Auth; auth.State != SignedIn || auth.Account != "" {
		t.Fatalf("first sign-in = %+v", auth)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(profile, "account-started")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("account query did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	previous := profile + "-previous"
	if err := os.Rename(profile, previous); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(previous, "allow-account"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := receiveMonitorValue(t, checked); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(previous, "account-finished")); err != nil {
		t.Fatalf("fixture did not complete its account lookup: %v", err)
	}
	expectNoMonitorFrame(t, changes)
}
