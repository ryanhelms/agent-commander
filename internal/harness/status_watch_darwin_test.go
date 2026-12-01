//go:build darwin && cgo

package harness

import (
	"errors"
	"os"
	"path/filepath"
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
