package privatestore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// Run only in a disposable mount namespace with CAP_SYS_ADMIN.
func TestRejectLegacyOverlapBindAliases(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_DISPOSABLE_BIND_MOUNT") != "1" {
		t.Skip("requires a disposable privileged mount namespace")
	}
	base := privateTestDirectory(t)
	original := filepath.Join(base, "original")
	child := filepath.Join(original, "child")
	alias := filepath.Join(base, "alias")
	for _, dir := range []string{original, child, alias} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Mount(original, alias, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := unix.Unmount(alias, 0); err != nil {
			t.Errorf("unmount disposable alias: %v", err)
		}
	})
	for _, tc := range []struct{ name, protected, source string }{
		{"alias source ancestor", child, alias},
		{"alias source descendant", original, filepath.Join(alias, "child")},
		{"alias identical", original, alias},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dst, err := OpenDirectory(tc.protected)
			if err != nil {
				t.Fatal(err)
			}
			defer dst.Close()
			src, err := OpenLegacyDirectory(tc.source)
			if err != nil {
				t.Fatal(err)
			}
			defer src.Close()
			dst.mu.Lock()
			src.dir.mu.Lock()
			err = rejectLegacyOverlap(dst, src.dir)
			src.dir.mu.Unlock()
			dst.mu.Unlock()
			if !errors.Is(err, ErrLegacyOverlap) {
				t.Fatalf("bind alias: %v", err)
			}
		})
	}
}

// A mount of a subtree hides the subtree's original parent from the opened
// path. Both the public checkout guard and the legacy migration guard must
// refuse this layout rather than infer disjointness from visible ancestors.
func TestHiddenBindParentFailsClosed(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_DISPOSABLE_BIND_MOUNT") != "1" {
		t.Skip("requires a disposable privileged mount namespace")
	}
	base := privateTestDirectory(t)
	original := filepath.Join(base, "original")
	sub := filepath.Join(original, "sub")
	alias := filepath.Join(base, "alias")
	for _, dir := range []string{original, sub, alias} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Mount(sub, alias, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := unix.Unmount(alias, 0); err != nil {
			t.Errorf("unmount disposable alias: %v", err)
		}
	})
	home := filepath.Join(alias, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	if store, err := openSecurityStore(home, original, func() ([]string, error) { return []string{original}, nil }); err == nil {
		store.Close()
		t.Fatal("checkout placement accepted hidden bind parent")
	}
	registered := false
	guarded, err := openSecurityStore(home, original, func() ([]string, error) {
		if registered {
			return []string{original}, nil
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	registered = true
	if err := guarded.WriteAtomic("policy.json", []byte("synthetic")); err == nil {
		t.Fatal("write accepted a newly registered hidden bind parent")
	}
	if err := guarded.Close(); err != nil {
		t.Fatal(err)
	}
	registry, err := openInstanceRegistry(home, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	dir, err := initializeInstanceStore(home, original, noCheckouts, nil)
	if err != nil {
		t.Fatal(err)
	}
	store, err := newInstanceStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	source, err := OpenLegacyDirectory(original)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err := store.CheckLegacyDirectory(source); !errors.Is(err, ErrInstanceIdentityUnavailable) {
		t.Fatalf("hidden bind parent accepted: %v", err)
	}
	store.checkpoint = func(stage string) error {
		if stage == "intent" {
			return errors.New("interrupt")
		}
		return nil
	}
	if err := setRecord(store, "replacement"); !errors.Is(err, ErrWriteUncertain) {
		t.Fatalf("interrupt: %v", err)
	}
	pending, exists, err := store.Pending()
	if err != nil || !exists {
		t.Fatalf("pending: %t %v", exists, err)
	}
	if err := store.CheckLegacyDirectoryForRecovery(source, pending); !errors.Is(err, ErrInstanceIdentityUnavailable) {
		t.Fatalf("recovery accepted hidden bind parent: %v", err)
	}
}
