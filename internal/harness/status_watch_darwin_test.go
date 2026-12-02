//go:build darwin && cgo

package harness

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestDarwinStatusWatcherCoalescesSignals(t *testing.T) {
	watcher := &darwinStatusWatcher{changes: make(chan struct{}, 1)}
	t.Cleanup(watcher.Close)
	watcher.signal(false)
	watcher.signal(true)
	watcher.signal(true)

	if got := len(watcher.changes); got != 1 {
		t.Fatalf("queued %d wakeups, want 1", got)
	}
	<-watcher.Changes()
	if !watcher.TakeKeychainChange() || watcher.TakeKeychainChange() {
		t.Fatal("Keychain dirty flag should survive coalescing and clear on take")
	}
	watcher.signal(false)
	<-watcher.Changes()
	if watcher.TakeKeychainChange() {
		t.Fatal("filesystem signal set the Keychain dirty flag")
	}
	watcher.Close()
	watcher.Close()
	watcher.signal(true)
	if _, ok := <-watcher.Changes(); ok || watcher.TakeKeychainChange() {
		t.Fatal("closed watcher left the channel open or accepted a callback")
	}
	if err := watcher.SetPaths(nil); err == nil {
		t.Fatal("closed watcher accepted a path update")
	}
}

func TestDarwinStatusWatcherKeychainRegistrationLifecycle(t *testing.T) {
	open := func() *darwinStatusWatcher {
		t.Helper()
		watcher, err := newStatusChangeWatcher()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(watcher.Close)
		return watcher.(*darwinStatusWatcher)
	}
	first, second := open(), open()
	subscription := first.keychain
	if second.keychain != subscription {
		t.Fatal("watchers should share one native registration")
	}

	first.Close()
	// Exercise delivery and unsubscription without changing any Keychain item.
	subscription.signal()
	if first.TakeKeychainChange() || !second.TakeKeychainChange() {
		t.Fatal("Keychain signal did not reach only the active watcher")
	}
	second.Close()
	reopened := open()
	if reopened.keychain == subscription {
		t.Fatal("last unsubscribe should retire the native registration")
	}
	subscription.signal()
	if reopened.TakeKeychainChange() {
		t.Fatal("retired subscription reached a new watcher")
	}
}

func TestDarwinStatusWatcherFSEventsLifecycle(t *testing.T) {
	watcher := &darwinStatusWatcher{changes: make(chan struct{}, 1)}
	t.Cleanup(watcher.Close)
	canonicalTempDir := func() string {
		t.Helper()
		// FSEvents reports canonical paths even if registration used an alias.
		directory, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return directory
	}
	first, second := []string{canonicalTempDir()}, []string{canonicalTempDir(), canonicalTempDir()}

	before := nextStatusCallbackID.Load()
	err := watcher.SetPaths(first)
	if errors.Is(err, errStatusFSEventsUnavailable) {
		if _, found := statusCallbacks.Load(uintptr(before + 1)); found || watcher.stream != nil {
			t.Fatal("failed FSEvents startup retained the callback or stream")
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	originalID := watcher.streamID
	if err := watcher.SetPaths(first); err != nil || watcher.streamID != originalID || !watcher.fseventPathsMatch(first) {
		t.Fatalf("unchanged paths did not retain the native stream: %v", err)
	}
	if err := watcher.SetPaths([]string{"/invalid\x00directory"}); err == nil {
		t.Fatal("accepted a path containing NUL")
	}
	if watcher.streamID != originalID || !watcher.fseventPathsMatch(first) {
		t.Fatal("failed path update displaced the active stream")
	}
	if err := watcher.SetPaths(second); err != nil || !watcher.fseventPathsMatch(second) {
		t.Fatalf("replacement paths did not reach the native stream: %v", err)
	}
	if _, found := statusCallbacks.Load(originalID); found || watcher.streamID == originalID {
		t.Fatal("replacement paths did not retire the previous stream")
	}
	replacementID := watcher.streamID
	callback, found := statusCallbacks.Load(replacementID)
	if !found {
		t.Fatal("replacement stream has no registered callback")
	}
	callback.(func())()
	select {
	case <-watcher.Changes():
	default:
		t.Fatal("registered callback did not wake the watcher")
	}
	if watcher.TakeKeychainChange() {
		t.Fatal("FSEvents callback marked the Keychain dirty")
	}
	if err := watcher.SetPaths(nil); err != nil || watcher.stream != nil || watcher.streamID != 0 {
		t.Fatalf("empty paths did not release the stream: %v", err)
	}
	if _, found := statusCallbacks.Load(replacementID); found {
		t.Fatal("empty paths left the retired callback registered")
	}
	if err := watcher.SetPaths(first); err != nil {
		t.Fatal(err)
	}
	reopenedID := watcher.streamID
	watcher.Close()
	if _, found := statusCallbacks.Load(reopenedID); found || watcher.stream != nil || watcher.streamID != 0 {
		t.Fatal("Close did not release the native stream and callback")
	}
}

func TestDarwinStatusWatcherFSEventsDaemonDelivery(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_FSEVENTS_DIAGNOSTIC") != "1" {
		t.Skip("set AGENT_COMMANDER_FSEVENTS_DIAGNOSTIC=1 to check host daemon delivery")
	}
	watcher := &darwinStatusWatcher{changes: make(chan struct{}, 1)}
	t.Cleanup(watcher.Close)

	newFile := func() string {
		t.Helper()
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "status")
		if err := os.WriteFile(file+".pending", []byte("new credential"), 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	setPath := func(file string) {
		t.Helper()
		if err := watcher.SetPaths([]string{filepath.Dir(file)}); err != nil {
			t.Fatal(err)
		}
	}
	changeFile := func(file string) {
		t.Helper()
		if err := os.Rename(file+".pending", file); err != nil {
			t.Fatal(err)
		}
		select {
		case <-watcher.Changes():
		case <-time.After(5 * time.Second):
			t.Fatal("FSEvents did not deliver a wake after atomically replacing the watched credential")
		}
		if watcher.TakeKeychainChange() {
			t.Fatal("FSEvents marked the Keychain dirty")
		}
	}

	first, second := newFile(), newFile()
	setPath(first)
	changeFile(first)

	setPath(second)
	select {
	case <-watcher.Changes():
	default:
	}
	changeFile(second)
}

func TestDarwinCredentialVnodeSignalsInPlaceWrite(t *testing.T) {
	watcher := &darwinStatusWatcher{changes: make(chan struct{}, 1)}
	t.Cleanup(watcher.Close)
	file := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(file, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	// Subscribe to only the file. Its directory cannot report an in-place
	// content change, and neither FSEvents nor Keychain is attached.
	watcher.vnodes = make(map[vnodeIdentity]watchedVnode)
	if err := watcher.followVnode(watcher.vnodes, file, info); err != nil {
		t.Fatal(err)
	}
	if len(watcher.vnodes) != 1 {
		t.Fatalf("expected a file watch, got %d", len(watcher.vnodes))
	}
	if err := os.WriteFile(file, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	receiveMonitorValue(t, watcher.Changes())
}

func TestDarwinCredentialVnodeRebindsAfterParentAndFileReplacement(t *testing.T) {
	watcher := &darwinStatusWatcher{changes: make(chan struct{}, 1)}
	t.Cleanup(watcher.Close)
	dir := filepath.Join(t.TempDir(), "profile")
	file := filepath.Join(dir, "auth.json")
	bind := func(count int) {
		t.Helper()
		// Duplicate spellings of the same vnode share the same subscription.
		if err := watcher.SetVnodePaths([]string{file, file}, nil); err != nil {
			t.Fatal(err)
		}
		if len(watcher.vnodes) != count || watcher.stream != nil || watcher.keychain != nil {
			t.Fatalf("wanted %d vnode watches and no other native subscriptions, got %d", count, len(watcher.vnodes))
		}
		select {
		case <-watcher.Changes(): // SetVnodePaths also requests a reconciliation after a rebind.
		default:
		}
	}
	activeFileID := func() uintptr {
		t.Helper()
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		stat := info.Sys().(*syscall.Stat_t)
		id := watcher.vnodes[vnodeIdentity{device: uint64(stat.Dev), inode: stat.Ino}].id
		if id == 0 {
			t.Fatal("the current credential inode is not watched")
		}
		return id
	}
	assertRetired := func(id uintptr) {
		t.Helper()
		if _, ok := statusCallbacks.Load(id); ok {
			t.Fatalf("retired credential callback %d is still registered", id)
		}
	}

	bind(1)
	writeFixtureCredential(t, file)
	receiveMonitorValue(t, watcher.Changes())
	bind(2)
	first := activeFileID()

	writeFixtureCredential(t, file)
	receiveMonitorValue(t, watcher.Changes())
	bind(2)
	assertRetired(first)
	replacement := activeFileID()

	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	receiveMonitorValue(t, watcher.Changes())
	bind(1)
	assertRetired(replacement)
	writeFixtureCredential(t, file)
	receiveMonitorValue(t, watcher.Changes())
	bind(2)
	recreated := activeFileID()

	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	receiveMonitorValue(t, watcher.Changes())
	bind(1)
	assertRetired(recreated)
	if watcher.TakeKeychainChange() {
		t.Fatal("file notifications marked the Keychain dirty")
	}

	var remaining uintptr
	for _, vnode := range watcher.vnodes {
		remaining = vnode.id
	}
	watcher.Close()
	assertRetired(remaining)
	if len(watcher.vnodes) != 0 {
		t.Fatal("Close retained vnode watches")
	}
}

type vnodeOnlyWatcher struct{ *darwinStatusWatcher }

func (vnodeOnlyWatcher) SetPaths([]string) error { return nil }

func TestDarwinVnodeTracksHarnessExecutableInPath(t *testing.T) {
	f := newFixture(t)
	executable := filepath.Join(f.bin, "qwen")
	m, err := newMonitor(t.TempDir(), f.env, []Entry{entry(t, "qwen")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	m.newWatcher = func() (statusChangeWatcher, error) {
		return vnodeOnlyWatcher{&darwinStatusWatcher{changes: make(chan struct{}, 1)}}, nil
	}
	first, updates := monitorSubscription(t, m)
	assertInstalled := func(status Status, installed bool) {
		t.Helper()
		if status.Installed != installed || installed && status.Executable != executable || !installed && status.Executable != "" {
			t.Fatalf("expected installed=%t at %q, got %+v", installed, executable, status)
		}
	}
	change := func(installed bool, action func() error) {
		t.Helper()
		f.advance(time.Minute)
		if err := action(); err != nil {
			t.Fatal(err)
		}
		assertInstalled(receiveMonitorValue(t, updates)[0], installed)
	}

	assertInstalled(first[0], false)
	change(true, func() error { return os.WriteFile(executable, []byte("#!/bin/sh\n"), 0o700) })
	change(false, func() error { return os.Chmod(executable, 0o600) })
	change(true, func() error { return os.Chmod(executable, 0o700) })
	change(false, func() error { return os.RemoveAll(f.bin) })
	change(true, func() error {
		if err := os.Mkdir(f.bin, 0o700); err != nil {
			return err
		}
		return os.WriteFile(executable, []byte("#!/bin/sh\n"), 0o700)
	})
	change(false, func() error { return os.Remove(executable) })
}

func TestDarwinVnodeTracksConfiguredExecutableOverrides(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	executable := filepath.Join(dir, "custom-claude")
	adapter := filepath.Join(dir, "custom-claude-acp")
	f.vars["AGENT_COMMANDER_CLAUDE"] = executable
	f.vars["AGENT_COMMANDER_CLAUDE_ACP"] = adapter
	m, err := newMonitor(t.TempDir(), f.env, []Entry{entry(t, "claude")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	m.newWatcher = func() (statusChangeWatcher, error) {
		return vnodeOnlyWatcher{&darwinStatusWatcher{changes: make(chan struct{}, 1)}}, nil
	}
	first, updates := monitorSubscription(t, m)
	assertInstalled := func(status Status, wantExecutable, wantAdapter bool) {
		t.Helper()
		if status.Installed != wantExecutable || status.ACP.Installed != wantAdapter {
			t.Fatalf("expected executable=%t adapter=%t, got %+v", wantExecutable, wantAdapter, status)
		}
	}
	change := func(wantExecutable, wantAdapter bool, action func() error) {
		t.Helper()
		f.advance(time.Minute)
		if err := action(); err != nil {
			t.Fatal(err)
		}
		assertInstalled(receiveMonitorValue(t, updates)[0], wantExecutable, wantAdapter)
	}

	assertInstalled(first[0], false, false)
	change(true, false, func() error { return os.WriteFile(executable, []byte("#!/bin/sh\n"), 0o700) })
	change(true, true, func() error { return os.WriteFile(adapter, []byte("#!/bin/sh\n"), 0o700) })
	change(true, false, func() error { return os.Chmod(adapter, 0o600) })
	change(true, true, func() error { return os.Chmod(adapter, 0o700) })
	change(false, true, func() error { return os.Remove(executable) })
}

func TestDarwinCredentialVnodeFindsNewPrivateCodexProfile(t *testing.T) {
	for _, test := range []struct {
		name       string
		hasProfile bool
	}{
		{name: "missing"},
		{name: "not private", hasProfile: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			f.install(t, "codex")
			profile := filepath.Join(f.home, "managed-codex")
			credential := filepath.Join(profile, "auth.json")
			f.vars["AGENT_COMMANDER_CODEX_PROFILE"] = profile
			f.outputs["codex login status"] = "Logged in using ChatGPT"
			if test.hasProfile {
				if err := os.Mkdir(profile, 0o755); err != nil {
					t.Fatal(err)
				}
				writeFixtureCredential(t, credential)
			}

			m, err := newMonitor(t.TempDir(), f.env, []Entry{entry(t, "codex")})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(m.Close)
			m.newWatcher = func() (statusChangeWatcher, error) {
				return vnodeOnlyWatcher{&darwinStatusWatcher{changes: make(chan struct{}, 1)}}, nil
			}
			first, updates := monitorSubscription(t, m)
			if first[0].Auth.State != Unknown {
				t.Fatalf("unavailable managed profile returned %+v", first[0].Auth)
			}
			f.advance(time.Minute)
			if test.hasProfile {
				if err := os.Chmod(profile, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFixtureCredential(t, credential)
			}
			if auth := receiveMonitorValue(t, updates)[0].Auth; auth.State != SignedIn {
				t.Fatalf("new private managed profile returned %+v", auth)
			}
		})
	}
}

// A signed-in Codex probe writes its own profile database. Exercise the
// actual FSEvents watcher so that write cannot schedule a second probe.
func TestDarwinCodexAccountWritesDoNotRetriggerHarnessProbe(t *testing.T) {
	f := newFixture(t)
	f.env.Now = time.Now
	profile := filepath.Join(f.home, "coordinator")
	if err := os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	f.vars["AGENT_COMMANDER_CODEX_PROFILE"] = profile
	credential := filepath.Join(profile, "auth.json")
	writeFixtureCredential(t, credential)
	script := `#!/bin/sh
IFS= read -r initialize || exit 1
printf '%s\n' '{"id":0,"result":{"userAgent":"fixture"}}'
IFS= read -r initialized || exit 1
IFS= read -r account || exit 1
printf '%s\n' 'new app server log' >> logs_2.sqlite
printf '%s\n' '{"id":1,"result":{"account":{"type":"chatgpt","email":"fixture@example.test","planType":"plus"}}}'
`
	if err := os.WriteFile(filepath.Join(f.bin, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := newMonitor(t.TempDir(), f.env, []Entry{entry(t, "codex")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	first, changes := monitorSubscription(t, m)
	if auth := first[0].Auth; auth.State != SignedIn || auth.Account != "fixture@example.test" {
		t.Fatalf("initial Codex auth = %+v", auth)
	}
	calls := f.callCount()
	select {
	case <-time.After(minSpacing + 500*time.Millisecond):
	case update := <-changes:
		t.Fatalf("the account query's database write triggered a refresh: %+v", update[0].Auth)
	}
	if got := f.callCount(); got != calls {
		t.Fatalf("the account query's database write ran %d additional status commands", got-calls)
	}

	f.mu.Lock()
	f.codes["codex login status"] = 1
	f.outputs["codex login status"] = "Not logged in\n"
	f.mu.Unlock()
	if err := os.Remove(credential); err != nil {
		t.Fatal(err)
	}
	if auth := receiveMonitorValue(t, changes)[0].Auth; auth.State != SignedOut || auth.Account != "" {
		t.Fatalf("credential removal produced %+v", auth)
	}
}

func TestDarwinClaudeCredentialVnodeFollowsKeychainOnlySelectorReplacement(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	firstProfile, secondProfile := t.TempDir(), t.TempDir()
	if err := os.Chmod(secondProfile, 0700); err != nil {
		t.Fatal(err)
	}
	selector := filepath.Join(t.TempDir(), "keychain-only")
	if err := os.Symlink(firstProfile, selector); err != nil {
		t.Fatal(err)
	}
	f.vars["CLAUDE_CONFIG_DIR"] = selector
	const authStatus = "claude auth status --json"
	f.outputs[authStatus] = `{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`
	m, err := newMonitor(t.TempDir(), f.env, []Entry{entry(t, "claude")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	m.newWatcher = func() (statusChangeWatcher, error) {
		return vnodeOnlyWatcher{&darwinStatusWatcher{changes: make(chan struct{}, 1)}}, nil
	}
	_, updates := monitorSubscription(t, m)
	receiveMonitorValue(t, m.CredentialChanges())
	first := m.ClaudeCredential()
	if first.Profile == "" || first.State != SignedOut {
		t.Fatalf("initial Keychain-only observation = %+v", first)
	}
	f.advance(time.Minute)
	calls := f.callCount()
	if err := os.WriteFile(filepath.Join(firstProfile, "fixture.log"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	expectNoMonitorFrame(t, updates)
	if got := f.callCount(); got != calls {
		t.Fatalf("an unrelated profile write ran %d extra commands", got-calls)
	}

	f.mu.Lock()
	f.outputs[authStatus] = `{"loggedIn":null}`
	f.mu.Unlock()
	if err := os.Symlink(secondProfile, selector+".pending"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(selector+".pending", selector); err != nil {
		t.Fatal(err)
	}
	receiveMonitorValue(t, m.CredentialChanges())
	want := ManagedClaudeProfileID(f.home, selector, f.env.Getenv)
	if got := m.ClaudeCredential(); want == "" || want == first.Profile || got != (CredentialObservation{Profile: want}) {
		t.Fatalf("new Keychain-only profile inherited an observation: %+v", got)
	}

	f.mu.Lock()
	f.outputs[authStatus] = `{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`
	f.mu.Unlock()
	f.advance(time.Minute)
	if err := os.Chmod(secondProfile, 0755); err != nil {
		t.Fatal(err)
	}
	receiveMonitorValue(t, m.CredentialChanges())
	if got := m.ClaudeCredential(); got != (CredentialObservation{Profile: want, State: SignedOut}) {
		t.Fatalf("mode change did not refresh the same profile: %+v", got)
	}
}
