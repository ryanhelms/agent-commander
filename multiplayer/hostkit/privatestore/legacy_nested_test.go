//go:build darwin || linux

package privatestore

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func nestedFixture(t *testing.T) (string, *LegacyDirectory) {
	t.Helper()
	root := privateTestDirectory(t)
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "user", "receipts"), 0700); err != nil {
		t.Fatal(err)
	}
	source, err := OpenLegacyDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })
	return root, source
}

func TestLegacyNestedListReadAndBounds(t *testing.T) {
	root, source := nestedFixture(t)
	child := filepath.Join(root, "user", "receipts")
	for name, value := range map[string]string{"b.json": "two", "a.json": "one", ".lock": ""} {
		if err := os.WriteFile(filepath.Join(child, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	components := []string{"user", "receipts"}
	names, exists, err := source.ListNested(components, 3)
	if err != nil || !exists || !reflect.DeepEqual(names, []string{".lock", "a.json", "b.json"}) {
		t.Fatalf("listing %v %t %v", names, exists, err)
	}
	if names, exists, err := source.ListNested(components, 2); !errors.Is(err, ErrLegacyBounds) || exists || names != nil {
		t.Fatalf("partial listing: %v %t %v", names, exists, err)
	}
	if data, exists, err := source.ReadNestedEntry(components, "a.json", 3); err != nil || !exists || string(data) != "one" {
		t.Fatalf("read %q %t %v", data, exists, err)
	}
	if data, exists, err := source.ReadNestedEntry(components, "a.json", 2); !errors.Is(err, ErrLegacyBounds) || exists || data != nil {
		t.Fatalf("oversized read %q %t %v", data, exists, err)
	}
	if _, exists, err := source.ReadNestedEntry(components, "absent.json", 10); err != nil || exists {
		t.Fatalf("absent entry: %t %v", exists, err)
	}
	if _, exists, err := source.ListNested([]string{"absent", "receipts"}, 1); err != nil || exists {
		t.Fatalf("absent subtree: %t %v", exists, err)
	}
	for _, components := range [][]string{{".."}, {"a/b"}, {"a", "b", "c"}} {
		if _, _, err := source.ListNested(components, 1); err == nil {
			t.Fatalf("accepted components %q", components)
		}
	}
	if _, _, err := source.ListNested(nil, legacyNestedMaxEntries+1); !errors.Is(err, ErrLegacyBounds) {
		t.Fatalf("accepted entry cap: %v", err)
	}
	if _, _, err := source.ReadNestedEntry(nil, "anything", legacyNestedMaxBytes+1); !errors.Is(err, ErrLegacyBounds) {
		t.Fatalf("accepted byte cap: %v", err)
	}
}

func TestLegacyNestedRejectsSymlinksSpecialFilesAndUnsafeModes(t *testing.T) {
	root, source := nestedFixture(t)
	child := filepath.Join(root, "user", "receipts")
	if err := os.Symlink("missing", filepath.Join(root, "dangling")); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := source.ListNested([]string{"dangling"}, 10); err == nil || exists {
		t.Fatalf("dangling directory treated as absent: %t %v", exists, err)
	}
	if err := os.Symlink("missing", filepath.Join(child, "link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(child, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(child, "dir"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "public"), []byte("secret"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "original"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(child, "original"), filepath.Join(child, "hardlink")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"link", "fifo", "dir", "public", "hardlink"} {
		if _, exists, err := source.ReadNestedEntry([]string{"user", "receipts"}, name, 100); err == nil || exists {
			t.Fatalf("accepted %s: %t %v", name, exists, err)
		}
	}
	if err := os.Chmod(filepath.Join(root, "user"), 0775); err != nil {
		t.Fatal(err)
	}
	if _, _, err := source.ListNested([]string{"user", "receipts"}, 10); err == nil {
		t.Fatal("accepted writable ancestor")
	}
}

func TestLegacyNestedDetectsReplacement(t *testing.T) {
	root, source := nestedFixture(t)
	func() {
		source.dir.mu.Lock()
		defer source.dir.mu.Unlock()
		nested, exists, err := openLegacyNestedLocked(source.dir, []string{"user", "receipts"})
		if err != nil || !exists {
			t.Fatalf("open: %t %v", exists, err)
		}
		defer nested.close()
		if err := os.Rename(filepath.Join(root, "user", "receipts"), filepath.Join(root, "user", "old")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(root, "user", "receipts"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := nested.validate(); !errors.Is(err, ErrLegacyChanged) {
			t.Fatalf("accepted changed child: %v", err)
		}
	}()
	if err := os.Rename(root, root+"-old"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root + "-old") })
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := source.ListNested([]string{"user", "receipts"}, 10); err == nil || exists {
		t.Fatalf("accepted replaced root: %t %v", exists, err)
	}
}

func TestLegacyNestedRemainsBoundToEnrolledSource(t *testing.T) {
	home, state := instanceStoreFixture(t)
	child := filepath.Join(state, "user", "receipts")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := initializeInstanceStore(home, state, noCheckouts, nil)
	if err != nil {
		t.Fatal(err)
	}
	store, err := newInstanceStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	source, err := OpenLegacyDirectory(state)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err := store.CheckLegacyDirectory(source); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := source.ListNested([]string{"user", "receipts"}, 10); err != nil || !exists {
		t.Fatalf("nested read: %t %v", exists, err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 5; i++ {
			if err := store.CheckLegacyDirectory(source); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 5; i++ {
			if _, _, err := source.ListNested([]string{"user", "receipts"}, 10); err != nil {
				errs <- err
				return
			}
		}
	}()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("source and protected-store lock order deadlocked")
	}
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(state), "other-source")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	replacement, err := OpenLegacyDirectory(other)
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()
	if err := store.CheckLegacyDirectory(replacement); !errors.Is(err, ErrInstanceReplaced) {
		t.Fatalf("accepted another source: %v", err)
	}
}
