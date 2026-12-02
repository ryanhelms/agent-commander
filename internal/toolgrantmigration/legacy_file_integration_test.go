//go:build darwin || linux

package toolgrantmigration

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"agentcommander.network/hostkit/privatestore"
)

func TestStageLegacyFileFromCheckoutToInstanceStore(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, repo := filepath.Join(base, "home"), filepath.Join(base, "repo")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "init", "-q", repo)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	state := repo
	if err := os.Chmod(state, 0755); err != nil {
		t.Fatal(err)
	}
	legacy := []byte("{\n  \"projects\": []\n}\n")
	file := filepath.Join(state, legacyGrantFile)
	if err := os.WriteFile(file, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	roots := func() ([]string, error) { return []string{repo}, nil }
	registry, err := privatestore.OpenInstanceRegistry(roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := privatestore.InitializeInstanceStore(state, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := StageLegacyFile(store, state); err != nil {
		t.Fatal(err)
	}
	if err := InspectLegacyFile(store, state); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, legacy) {
		t.Fatalf("legacy source changed: %v", err)
	}
	if err := os.WriteFile(file, []byte(`{"projects":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := InspectLegacyFile(store, state); !errors.Is(err, ErrStagedMismatch) {
		t.Fatalf("source change was not detected: %v", err)
	}
}

func TestStageLegacyFileRejectsInsecureSource(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	for _, path := range []string{home, state} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	roots := func() ([]string, error) { return nil, nil }
	registry, err := privatestore.OpenInstanceRegistry(roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := privatestore.InitializeInstanceStore(state, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	otherState := filepath.Join(base, "other-state")
	if err := os.Mkdir(otherState, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherState, legacyGrantFile), []byte(`{"projects":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := StageLegacyFile(store, otherState); !errors.Is(err, privatestore.ErrInstanceReplaced) {
		t.Fatalf("accepted another service's state: %v", err)
	}
	if err := InspectLegacyFile(store, otherState); !errors.Is(err, privatestore.ErrInstanceReplaced) {
		t.Fatalf("inspected another service's state: %v", err)
	}
	file := filepath.Join(state, legacyGrantFile)
	other := filepath.Join(base, "other")
	if err := os.WriteFile(other, []byte(`{"projects":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, file); err != nil {
		t.Fatal(err)
	}
	if err := StageLegacyFile(store, state); err == nil {
		t.Fatal("accepted symlinked grants")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"projects":[]}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := StageLegacyFile(store, state); err == nil {
		t.Fatal("accepted nonprivate grants")
	}
	if err := Inspect(store, []byte(`{"projects":[]}`)); !errors.Is(err, ErrStagedMissing) {
		t.Fatalf("insecure source staged a copy: %v", err)
	}
}
