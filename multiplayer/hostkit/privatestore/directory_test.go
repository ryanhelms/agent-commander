//go:build darwin || linux

package privatestore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func privateTestDirectory(t *testing.T) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(parent, "commander-private-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestDirectoryReadWriteAndRestart(t *testing.T) {
	dir := privateTestDirectory(t)
	store, err := OpenDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAtomic("state.json", []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAtomic("state.json", []byte("second")); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	data, err := store.Read("state.json", 6)
	if err != nil || string(data) != "second" {
		t.Fatalf("read %q: %v", data, err)
	}
	if _, err := store.Read("state.json", 5); err == nil {
		t.Fatal("accepted oversized file")
	}
}

func TestDirectoryRejectsUnsafePathsAndModes(t *testing.T) {
	dir := privateTestDirectory(t)
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if store, err := OpenDirectory(dir); err == nil {
		store.Close()
		t.Fatal("accepted public directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	link := dir + "-link"
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
	if store, err := OpenDirectory(link); err == nil {
		store.Close()
		t.Fatal("followed directory symlink")
	}
	store, err := OpenDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.WriteAtomic("../outside", nil); err == nil {
		t.Fatal("accepted path traversal")
	}
	if err := os.Symlink("target", filepath.Join(dir, "state")); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAtomic("state", []byte("data")); err == nil {
		t.Fatal("replaced symlink")
	}
	if _, err := store.Read("state", 100); err == nil {
		t.Fatal("followed file symlink")
	}
	if err := os.WriteFile(filepath.Join(dir, "public"), []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read("public", 100); err == nil {
		t.Fatal("read public file")
	}
	if err := store.WriteAtomic("public", []byte("replacement")); err == nil {
		t.Fatal("overwrote a public file")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "public")); err != nil || string(data) != "data" {
		t.Fatalf("failed write changed the file to %q: %v", data, err)
	}
	if matches, err := filepath.Glob(filepath.Join(dir, ".tmp-*")); err != nil || len(matches) != 0 {
		t.Fatalf("failed write left temporary files %v: %v", matches, err)
	}
	if err := os.Link(filepath.Join(dir, "public"), filepath.Join(dir, "hardlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "public"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read("hardlink", 100); err == nil {
		t.Fatal("read a multiply linked file")
	}
}

func TestLegacyDirectoryAllowsReadOnlySearchableOwnerDirectory(t *testing.T) {
	dir := privateTestDirectory(t)
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "legacy"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if store, err := OpenDirectory(dir); err == nil {
		store.Close()
		t.Fatal("ordinary private store accepted public directory")
	}
	legacy, err := OpenLegacyDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	raw, exists, err := legacy.ReadEntry("legacy", 100)
	if err != nil || !exists || string(raw) != "private" {
		t.Fatalf("read %q %t: %v", raw, exists, err)
	}
	if err := os.Chmod(dir, 0775); err != nil {
		t.Fatal(err)
	}
	if _, _, err := legacy.ReadEntry("legacy", 100); err == nil {
		t.Fatal("accepted directory writable by others")
	}
	if open, err := OpenLegacyDirectory(dir); err == nil {
		open.Close()
		t.Fatal("opened directory writable by others")
	}
}

func TestDirectoryDetectsAncestorReplacement(t *testing.T) {
	base := privateTestDirectory(t)
	parent, child := filepath.Join(base, "parent"), filepath.Join(base, "parent", "store")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := OpenDirectory(child)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := os.Rename(parent, parent+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAtomic("state", []byte("value")); err == nil {
		t.Fatal("accepted replaced ancestor")
	}
	if _, err := os.Stat(filepath.Join(parent+"-old", "store", "state")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("write occurred in moved directory: %v", err)
	}
}

func TestSameUserCanReadPrivateDirectory(t *testing.T) {
	dir := privateTestDirectory(t)
	store, err := OpenDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.WriteAtomic("state", []byte("value")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "state"))
	if err != nil || string(data) != "value" {
		t.Fatalf("same-user read %q: %v", data, err)
	}
}

func TestInterruptedTemporaryFileDoesNotReplaceState(t *testing.T) {
	dir := privateTestDirectory(t)
	store, err := OpenDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAtomic("state", []byte("committed")); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".tmp-interrupted"), []byte("unfinished"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err = OpenDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	data, err := store.Read("state", 100)
	if err != nil || string(data) != "committed" {
		t.Fatalf("read committed state %q: %v", data, err)
	}
}
