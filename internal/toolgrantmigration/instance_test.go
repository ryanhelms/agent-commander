//go:build darwin || linux

package toolgrantmigration

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"agentcommander.network/hostkit/privatestore"
)

func TestStagedInstanceSurvivesRestart(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	roots := func() ([]string, error) { return nil, nil }
	registry, err := privatestore.OpenInstanceRegistry(roots)
	if err != nil {
		t.Fatal(err)
	}
	if err = registry.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err = registry.Close(); err != nil {
		t.Fatal(err)
	}
	instance, err := privatestore.InitializeInstanceStore(state, roots)
	if err != nil {
		t.Fatal(err)
	}
	legacy := []byte("{\n  \"projects\": []\n}\n")
	if err = Stage(instance, legacy); err != nil {
		t.Fatal(err)
	}
	if err = instance.Close(); err != nil {
		t.Fatal(err)
	}
	instance, err = privatestore.OpenInstanceStore(state, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close()
	if err = Inspect(instance, legacy); err != nil {
		t.Fatal(err)
	}
	if err = Stage(instance, legacy); !errors.Is(err, ErrAlreadyStaged) {
		t.Fatalf("restart reimport: %v", err)
	}
	if err = Inspect(instance, []byte(`{"projects":[]}`)); !errors.Is(err, ErrStagedMismatch) {
		t.Fatalf("different legacy: %v", err)
	}
}
