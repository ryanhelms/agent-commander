//go:build darwin || linux

package privatestore

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Tree contents and modes, rather than access times, establish that an open
// did not create or rewrite application files. All trees are synthetic.
func existingFixtureTree(t *testing.T, root string) map[string]string {
	t.Helper()
	result := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		value := info.Mode().String()
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			value += fmt.Sprintf(" %x", sha256.Sum256(data))
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			value += " " + target
		}
		result[rel] = value
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func assertExistingFixtureUnchanged(t *testing.T, root string, before map[string]string) {
	t.Helper()
	if after := existingFixtureTree(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("existing-only open changed files: before=%v after=%v", before, after)
	}
}

func TestOpenExistingMissingPathsNeverCreate(t *testing.T) {
	for _, count := range []int{0, 1, 2, 3} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			base := privateTestDirectory(t)
			home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
			for _, dir := range []string{home, state} {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			path := home
			for i, part := range []string{".agent-commander", "security", "registry"} {
				if i >= count {
					break
				}
				path = filepath.Join(path, part)
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			before := existingFixtureTree(t, base)
			if dir, err := openInstanceStore(home, state, noCheckouts); err == nil {
				_ = dir.Close()
				t.Fatal("missing path opened")
			}
			assertExistingFixtureUnchanged(t, base, before)
		})
	}
}

func TestOpenExistingHomeInsideCheckoutNeverCreates(t *testing.T) {
	for _, count := range []int{0, 1, 2, 3, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			base := privateTestDirectory(t)
			home, state := filepath.Join(base, "checkout"), filepath.Join(base, "state")
			for _, dir := range []string{home, state, filepath.Join(home, ".git")} {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			path := home
			for i, part := range []string{".agent-commander", "security", "registry"} {
				if i >= count {
					break
				}
				path = filepath.Join(path, part)
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if count == 4 {
				if err := os.WriteFile(filepath.Join(path, ".lock"), []byte("existing"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := existingFixtureTree(t, base)
			roots := func() ([]string, error) { return []string{home}, nil }
			if dir, err := openInstanceStore(home, state, roots); err == nil {
				_ = dir.Close()
				t.Fatal("checkout home opened")
			} else if count >= 3 && !errors.Is(err, ErrRepositoryPlacement) {
				t.Fatalf("wrong placement error: %v", err)
			}
			assertExistingFixtureUnchanged(t, base, before)
		})
	}
}

func TestOpenExistingPlacementPrecedesLockOpen(t *testing.T) {
	base := privateTestDirectory(t)
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	for _, dir := range []string{home, state, filepath.Join(home, ".agent-commander"), filepath.Join(home, ".agent-commander", "security"), filepath.Join(home, ".agent-commander", "security", "registry")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	lock := filepath.Join(home, ".agent-commander", "security", "registry", ".lock")
	if err := os.Symlink("missing", lock); err != nil {
		t.Fatal(err)
	}
	before := existingFixtureTree(t, base)
	unavailable := errors.New("independent inventory unavailable")
	calls := 0
	roots := func() ([]string, error) { calls++; return nil, unavailable }
	if dir, err := openInstanceStore(home, state, roots); !errors.Is(err, unavailable) {
		if dir != nil {
			_ = dir.Close()
		}
		t.Fatalf("inventory did not precede lock open: %v", err)
	}
	if calls == 0 {
		t.Fatal("independent inventory not checked")
	}
	assertExistingFixtureUnchanged(t, base, before)
}

func TestOpenExistingRegistryRefusesSymlinkAndGitCommonDir(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		base := privateTestDirectory(t)
		home, state, other := filepath.Join(base, "home"), filepath.Join(base, "state"), filepath.Join(base, "other")
		for _, dir := range []string{home, state, other} {
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(other, filepath.Join(home, ".agent-commander")); err != nil {
			t.Fatal(err)
		}
		before := existingFixtureTree(t, base)
		if dir, err := openInstanceStore(home, state, noCheckouts); err == nil {
			_ = dir.Close()
			t.Fatal("registry symlink accepted")
		}
		assertExistingFixtureUnchanged(t, base, before)
	})
	t.Run("git-common", func(t *testing.T) {
		base := privateTestDirectory(t)
		home, checkout, state := filepath.Join(base, "common"), filepath.Join(base, "checkout"), filepath.Join(base, "state")
		for _, dir := range []string{home, checkout, state, filepath.Join(home, "objects"), filepath.Join(home, ".agent-commander"), filepath.Join(home, ".agent-commander", "security"), filepath.Join(home, ".agent-commander", "security", "registry")} {
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		// No HEAD marker: only the independently supplied checkout's Git
		// pointer reveals that this path is a common Git directory.
		if err := os.WriteFile(filepath.Join(checkout, ".git"), []byte("gitdir: "+home+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		before := existingFixtureTree(t, base)
		roots := func() ([]string, error) { return []string{checkout}, nil }
		if dir, err := openInstanceStore(home, state, roots); !errors.Is(err, ErrRepositoryPlacement) {
			if dir != nil {
				_ = dir.Close()
			}
			t.Fatalf("common dir accepted: %v", err)
		}
		assertExistingFixtureUnchanged(t, base, before)
	})
}

func TestOpenExistingMissingRecordsAndEnrollment(t *testing.T) {
	for _, kind := range []string{"registry-lock", "registry-marker", "registry-snapshot", "registry-corrupt", "instance-lock", "instance-marker", "instance-marker-corrupt", "instance-key", "instance-key-corrupt", "unregistered"} {
		t.Run(kind, func(t *testing.T) {
			home, state := instanceStoreFixture(t)
			dir, err := initializeInstanceStore(home, state, noCheckouts, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := dir.Close(); err != nil {
				t.Fatal(err)
			}
			_, record, err := getInstanceStoreRecord(home, state, noCheckouts)
			if err != nil {
				t.Fatal(err)
			}
			registry := filepath.Join(home, ".agent-commander", "security", "registry")
			instance := filepath.Join(home, ".agent-commander", "security", "instances", record.ID)
			switch kind {
			case "registry-lock":
				err = os.Remove(filepath.Join(registry, ".lock"))
			case "registry-marker":
				err = os.Remove(filepath.Join(registry, "registry.marker"))
			case "registry-snapshot":
				err = os.Remove(filepath.Join(registry, "instances.json"))
			case "registry-corrupt":
				err = os.WriteFile(filepath.Join(registry, "instances.json"), []byte("corrupt"), 0600)
			case "instance-lock":
				err = os.Remove(filepath.Join(instance, ".lock"))
			case "instance-marker":
				err = os.Remove(filepath.Join(instance, instanceMarker))
			case "instance-marker-corrupt":
				err = os.WriteFile(filepath.Join(instance, instanceMarker), []byte("corrupt"), 0600)
			case "instance-key":
				err = os.Remove(filepath.Join(instance, instanceKey))
			case "instance-key-corrupt":
				err = os.WriteFile(filepath.Join(instance, instanceKey), []byte("corrupt"), 0600)
			case "unregistered":
				state = filepath.Join(home, "unregistered")
				err = os.Mkdir(state, 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			before := existingFixtureTree(t, home)
			store, err := openInstanceStore(home, state, noCheckouts)
			if err == nil {
				_ = store.Close()
				t.Fatalf("%s accepted", kind)
			}
			assertExistingFixtureUnchanged(t, home, before)
		})
	}
}

func TestOpenExistingPublicCustomStateInCheckout(t *testing.T) {
	base := privateTestDirectory(t)
	home, checkout := filepath.Join(base, "home"), filepath.Join(base, "checkout")
	for _, dir := range []string{home, checkout, filepath.Join(checkout, ".git")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	roots := func() ([]string, error) { return []string{checkout}, nil }
	registry, err := OpenInstanceRegistry(roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := InitializeInstanceStore(checkout, roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	before := existingFixtureTree(t, base)
	store, err = OpenInstanceStore(checkout, roots)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.InstanceID(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	assertExistingFixtureUnchanged(t, base, before)
}

func TestOpenExistingRejectsUnsafeRegistryLock(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "file-mode"} {
		t.Run(kind, func(t *testing.T) {
			base := privateTestDirectory(t)
			home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
			for _, dir := range []string{home, state, filepath.Join(home, ".agent-commander"), filepath.Join(home, ".agent-commander", "security"), filepath.Join(home, ".agent-commander", "security", "registry")} {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			lock := filepath.Join(home, ".agent-commander", "security", "registry", ".lock")
			if kind == "symlink" {
				if err := os.Symlink("missing", lock); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(lock, []byte("synthetic"), 0600); err != nil {
					t.Fatal(err)
				}
				if kind == "hardlink" {
					if err := os.Link(lock, lock+"-alias"); err != nil {
						t.Fatal(err)
					}
				}
				if kind == "file-mode" {
					if err := os.Chmod(lock, 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			before := existingFixtureTree(t, base)
			if dir, err := openInstanceStore(home, state, noCheckouts); err == nil {
				_ = dir.Close()
				t.Fatalf("accepted %s", kind)
			}
			assertExistingFixtureUnchanged(t, base, before)
		})
	}
}
