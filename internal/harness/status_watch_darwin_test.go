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

func TestDarwinStatusWatcherFSEvents(t *testing.T) {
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
	before := nextStatusCallbackID.Load()
	err := watcher.SetPaths([]string{filepath.Dir(first)})
	if errors.Is(err, errStatusFSEventsUnavailable) {
		if _, found := statusCallbacks.Load(uintptr(before + 1)); found || watcher.stream != nil {
			t.Fatal("failed FSEvents startup retained the callback or stream")
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	originalID := watcher.streamID
	setPath(first)
	if watcher.streamID != originalID {
		t.Fatal("unchanged paths replaced the stream")
	}
	if err := watcher.SetPaths([]string{"/invalid\x00directory"}); err == nil {
		t.Fatal("accepted a path containing NUL")
	}
	if watcher.streamID != originalID {
		t.Fatal("failed path update displaced the active stream")
	}
	changeFile(first)

	setPath(second)
	if _, found := statusCallbacks.Load(originalID); found || watcher.streamID == originalID {
		t.Fatal("replacement paths did not retire the previous stream")
	}
	select {
	case <-watcher.Changes():
	default:
	}
	changeFile(second)
	if err := watcher.SetPaths(nil); err != nil {
		t.Fatal(err)
	}
	if watcher.stream != nil {
		t.Fatal("empty paths did not release the stream")
	}
	setPath(first)
	watcher.Close()
	if watcher.stream != nil {
		t.Fatal("Close did not release the stream")
	}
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
	watcher.vnodes = make(map[credentialVnodeIdentity]credentialVnode)
	if err := watcher.followCredentialVnode(watcher.vnodes, file, info); err != nil {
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
		if err := watcher.SetCredentials([]string{file, file}, nil); err != nil {
			t.Fatal(err)
		}
		if len(watcher.vnodes) != count || watcher.stream != nil || watcher.keychain != nil {
			t.Fatalf("wanted %d vnode watches and no other native subscriptions, got %d", count, len(watcher.vnodes))
		}
		select {
		case <-watcher.Changes(): // SetCredentials also requests a reconciliation after a rebind.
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
		id := watcher.vnodes[credentialVnodeIdentity{device: uint64(stat.Dev), inode: stat.Ino}].id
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

type credentialVnodeOnlyWatcher struct{ *darwinStatusWatcher }

func (credentialVnodeOnlyWatcher) SetPaths([]string) error { return nil }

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
				return credentialVnodeOnlyWatcher{&darwinStatusWatcher{changes: make(chan struct{}, 1)}}, nil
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
