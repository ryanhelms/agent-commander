//go:build darwin || linux

package workspacepolicy

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"agentcommander.network/hostkit/privatestore"
)

func TestPersistedPolicyJournaledStoreAcrossRestart(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, repo := filepath.Join(base, "home"), filepath.Join(base, "repo")
	for _, path := range []string{home, repo} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	git := exec.Command("git", "init", "-q", repo)
	git.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	if output, err := git.CombinedOutput(); err != nil {
		t.Fatalf("initialize checkout: %v: %s", err, output)
	}
	state := filepath.Join(repo, "custom-state")
	if err := os.Mkdir(state, 0700); err != nil {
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
	policy, err := NewPersisted(store)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, _, _, _ := fixture()
	if err := policy.Initialize(snapshot); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = privatestore.OpenInstanceStore(state, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	policy, _ = NewPersisted(store)
	got, err := policy.Load()
	if err != nil || got.Revision != 1 || len(got.Workspaces) != 1 {
		t.Fatalf("restart policy: %+v %v", got, err)
	}
	entries, err := os.ReadDir(state)
	if err != nil || len(entries) != 0 {
		t.Fatalf("service state contains policy: %v %v", entries, err)
	}
}
