//go:build darwin || linux

package workspacepolicy

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"agentcommander.network/hostkit/privatestore"
)

func TestLegacyPersonalImportPersistsOutsideCheckoutAcrossRestart(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, repo := filepath.Join(base, "home"), filepath.Join(base, "repo")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	git := exec.Command("git", "init", "-q", repo)
	git.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
	if output, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	legacy := []byte(`{"projects":[{"id":"p-one","name":"Project"}]}`)
	legacyPath := filepath.Join(repo, "state.json")
	if err := os.WriteFile(legacyPath, legacy, 0600); err != nil {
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
	store, err := privatestore.InitializeInstanceStore(repo, roots)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := NewPersisted(store)
	if err != nil {
		t.Fatal(err)
	}
	input := LegacyPersonalProjects{WorkspaceID: "ws-owner", ProjectIDs: []string{"p-one"}}
	if err := ImportLegacyPersonalProjects(policy, input); err != nil {
		t.Fatal(err)
	}
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = privatestore.OpenInstanceStore(repo, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	policy, err = NewPersisted(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := ImportLegacyPersonalProjects(policy, input); err != nil {
		t.Fatalf("restart retry: %v", err)
	}
	again, err := policy.CurrentVersion()
	if err != nil || again != version {
		t.Fatalf("restart changed policy: %+v -> %+v, %v", version, again, err)
	}
	got, err := os.ReadFile(legacyPath)
	if err != nil || !bytes.Equal(got, legacy) {
		t.Fatalf("legacy state changed: %v", err)
	}
	entries, err := os.ReadDir(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name() != ".git" || entries[1].Name() != "state.json" {
		t.Fatalf("unexpected checkout entries: %v", entries)
	}
}

func TestLegacyPersonalImportSurvivesProcessExitBeforeAcknowledgement(t *testing.T) {
	if os.Getenv("COMMANDER_LEGACY_IMPORT_CHILD") == "1" {
		repo := os.Getenv("COMMANDER_LEGACY_IMPORT_REPO")
		roots := func() ([]string, error) { return []string{repo}, nil }
		store, err := privatestore.OpenInstanceStore(repo, roots)
		if err != nil {
			t.Fatal(err)
		}
		policy, err := NewPersisted(store)
		if err != nil {
			t.Fatal(err)
		}
		if err := ImportLegacyPersonalProjects(policy, LegacyPersonalProjects{WorkspaceID: "ws-owner", ProjectIDs: []string{"p-one"}}); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(os.Stdout, "durable")
		time.Sleep(30 * time.Second) // The parent kills this process before acknowledgement and Close.
		return
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, repo := filepath.Join(base, "home"), filepath.Join(base, "repo")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	git := exec.Command("git", "init", "-q", repo)
	git.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
	if output, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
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
	store, err := privatestore.InitializeInstanceStore(repo, roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestLegacyPersonalImportSurvivesProcessExitBeforeAcknowledgement$")
	child.Env = append(os.Environ(), "COMMANDER_LEGACY_IMPORT_CHILD=1", "COMMANDER_LEGACY_IMPORT_REPO="+repo)
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	ready := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(stdout).ReadString('\n'); ready <- line }()
	select {
	case line := <-ready:
		if line != "durable\n" {
			t.Fatalf("child failed before durable import: %q", line)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("child did not finish durable import")
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	store, err = privatestore.OpenInstanceStore(repo, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	policy, err := NewPersisted(store)
	if err != nil {
		t.Fatal(err)
	}
	input := LegacyPersonalProjects{WorkspaceID: "ws-owner", ProjectIDs: []string{"p-one"}}
	if err := ImportLegacyPersonalProjects(policy, input); err != nil {
		t.Fatalf("retry after process exit: %v", err)
	}
	loaded, err := policy.Load()
	if err != nil || loaded.Revision != 1 || len(loaded.Projects) != 1 || len(loaded.Workspaces[0].Grants) != 0 {
		t.Fatalf("recovered policy: %+v %v", loaded, err)
	}
}
