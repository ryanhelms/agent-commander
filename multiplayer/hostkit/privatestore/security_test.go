//go:build darwin || linux

package privatestore

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func noCheckouts() ([]string, error) { return nil, nil }

func gitFixture(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
}

func TestSecurityStoreCustomStateInCheckoutAndRestart(t *testing.T) {
	base := privateTestDirectory(t)
	home := filepath.Join(base, "home")
	repo := filepath.Join(base, "repo")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, "init", "-q", repo)
	state := filepath.Join(repo, "custom-state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	roots := func() ([]string, error) { return []string{repo}, nil }
	store, err := openSecurityStore(home, state, roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAtomic("policy", []byte("secret policy")); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = openSecurityStore(home, state, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	data, err := store.Read("policy", 100)
	if err != nil || string(data) != "secret policy" {
		t.Fatalf("read %q: %v", data, err)
	}
	entries, err := os.ReadDir(state)
	if err != nil || len(entries) != 0 {
		t.Fatalf("custom checkout state contains security files %v: %v", entries, err)
	}
}

func TestSecurityStoreUsesUserHomeAndSeparateServiceNamespaces(t *testing.T) {
	home := privateTestDirectory(t)
	t.Setenv("HOME", home)
	firstState, secondState := filepath.Join(home, "first-state"), filepath.Join(home, "second-state")
	if err := os.Mkdir(firstState, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(secondState, 0700); err != nil {
		t.Fatal(err)
	}
	first, err := OpenSecurityStore(firstState, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := OpenSecurityStore(secondState, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := first.WriteAtomic("state", []byte("first")); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Read("state", 100); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("service instances share state: %v", err)
	}
}

func TestSecurityStoreRejectsGitLayouts(t *testing.T) {
	base := privateTestDirectory(t)
	repo := filepath.Join(base, "repo")
	bare := filepath.Join(base, "bare.git")
	linked := filepath.Join(base, "linked")
	gitFixture(t, "init", "-q", repo)
	gitFixture(t, "-C", repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-q", "--allow-empty", "-m", "fixture")
	gitFixture(t, "-C", repo, "worktree", "add", "-q", "--detach", linked)
	gitFixture(t, "init", "-q", "--bare", bare)
	for name, home := range map[string]string{"worktree": repo, "linked worktree": linked, "bare": bare, "common git directory": filepath.Join(repo, ".git"), "linked git directory": filepath.Join(repo, ".git", "worktrees", "linked")} {
		t.Run(name, func(t *testing.T) {
			store, err := openSecurityStore(home, base, noCheckouts)
			if store != nil {
				store.Close()
			}
			if !errors.Is(err, ErrRepositoryPlacement) {
				t.Fatalf("expected repository rejection, got %v", err)
			}
		})
	}
}

func TestSecurityStoreRejectsExternalCommonDirectoryWithoutHEAD(t *testing.T) {
	base := privateTestDirectory(t)
	repo, common, linked := filepath.Join(base, "repo"), filepath.Join(base, "common"), filepath.Join(base, "linked")
	gitFixture(t, "init", "-q", "--separate-git-dir", common, repo)
	gitFixture(t, "-C", repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-q", "--allow-empty", "-m", "fixture")
	gitFixture(t, "-C", repo, "worktree", "add", "-q", "--detach", linked)
	// The linked worktree remains valid with its own HEAD when the shared
	// metadata directory has no HEAD, so marker checks alone are insufficient.
	if err := os.Remove(filepath.Join(common, "HEAD")); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, "-C", linked, "rev-parse", "--git-common-dir")
	store, err := openSecurityStore(common, base, func() ([]string, error) { return []string{linked}, nil })
	if store != nil {
		store.Close()
	}
	if !errors.Is(err, ErrRepositoryPlacement) {
		t.Fatalf("accepted external Git common directory: %v", err)
	}
}

func TestSecurityStoreRechecksInventoryAndGitMarkers(t *testing.T) {
	base := privateTestDirectory(t)
	var roots []string
	var inventoryErr error
	store, err := openSecurityStore(base, base, func() ([]string, error) { return roots, inventoryErr })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.WriteAtomic("state", []byte("original")); err != nil {
		t.Fatal(err)
	}
	inventoryErr = errors.New("inventory unavailable")
	if err := store.WriteAtomic("state", []byte("bad")); err == nil {
		t.Fatal("accepted unavailable inventory")
	}
	inventoryErr = nil
	roots = []string{base}
	if err := store.WriteAtomic("state", []byte("bad")); !errors.Is(err, ErrRepositoryPlacement) {
		t.Fatalf("accepted overlapping checkout: %v", err)
	}
	roots = nil
	alias := base + "-alias"
	if err := os.Symlink(base, alias); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(alias) })
	roots = []string{alias}
	if err := store.WriteAtomic("state", []byte("bad")); !errors.Is(err, ErrRepositoryPlacement) {
		t.Fatalf("accepted aliased checkout: %v", err)
	}
	roots = nil
	if err := os.WriteFile(filepath.Join(base, ".git"), []byte("gitdir: elsewhere"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read("state", 100); !errors.Is(err, ErrRepositoryPlacement) {
		t.Fatalf("accepted newly initialized repository: %v", err)
	}
}

func TestReadEntryDistinguishesMissingCheckoutFromMissingFile(t *testing.T) {
	base := privateTestDirectory(t)
	checkout := filepath.Join(base, "checkout")
	if err := os.Mkdir(checkout, 0700); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := openSecurityStore(home, base, func() ([]string, error) { return []string{checkout}, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, exists, err := store.ReadEntry("missing", 32); err != nil || exists {
		t.Fatalf("missing record: exists=%t err=%v", exists, err)
	}
	if err := os.Remove(checkout); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := store.ReadEntry("missing", 32); err == nil || exists || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing checkout: exists=%t err=%v", exists, err)
	}
}

func TestSecurityStoreRejectsRetargetedPath(t *testing.T) {
	base := privateTestDirectory(t)
	home := filepath.Join(base, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := openSecurityStore(home, base, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	security := filepath.Join(home, ".agent-commander", "security")
	if err := os.Rename(security, security+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(security+"-old", security); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAtomic("state", []byte("secret")); err == nil {
		t.Fatal("accepted retargeted directory")
	}
	if reopened, err := openSecurityStore(home, base, noCheckouts); err == nil {
		reopened.Close()
		t.Fatal("followed security directory symlink")
	}
}

func TestSecurityStoreAliasAndLock(t *testing.T) {
	base := privateTestDirectory(t)
	home := filepath.Join(base, "home")
	state := filepath.Join(base, "state")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "state-alias")
	if err := os.Symlink(state, alias); err != nil {
		t.Fatal(err)
	}
	store, err := openSecurityStore(home, state, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAtomic("state", []byte("committed")); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAtomic(".lock", []byte("bad")); err == nil {
		t.Fatal("allowed replacement of lock")
	}
	for _, name := range []string{".LOCK", ".locK"} {
		if err := store.WriteAtomic(name, []byte("bad")); err == nil {
			t.Fatalf("allowed lock alias %q", name)
		}
	}
	second, err := openSecurityStore(home, alias, noCheckouts)
	if second != nil {
		second.Close()
	}
	if !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("alias did not share lock: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = openSecurityStore(home, alias, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	data, err := store.Read("state", 100)
	if err != nil || string(data) != "committed" {
		t.Fatalf("alias read %q: %v", data, err)
	}
}

func TestSecurityStoreCaseAlias(t *testing.T) {
	base := privateTestDirectory(t)
	home, state, alias := filepath.Join(base, "home"), filepath.Join(base, "CaseSensitiveProbe"), filepath.Join(base, "casesensitiveprobe")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(alias)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("filesystem is case-sensitive")
	}
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(state)
	if err != nil || !os.SameFile(info, original) {
		t.Fatal("case alias does not identify the same directory")
	}
	first, err := openSecurityStore(home, state, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	other, err := openSecurityStore(home, alias, noCheckouts)
	if other != nil {
		other.Close()
	}
	if !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("case alias opened separate store: %v", err)
	}
}

func TestEnsurePrivateDirectoryRetriesParentSync(t *testing.T) {
	base := privateTestDirectory(t)
	path := filepath.Join(base, "created")
	failure := errors.New("sync failure")
	if err := ensurePrivateDirectory(path, func(string) error { return failure }); !errors.Is(err, failure) {
		t.Fatalf("missing sync failure: %v", err)
	}
	called := 0
	if err := ensurePrivateDirectory(path, func(parent string) error {
		called++
		if parent != base {
			t.Fatal("wrong parent")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Fatal("did not retry parent sync for existing directory")
	}
}

func TestSecurityStoreProcessLock(t *testing.T) {
	if mode := os.Getenv("COMMANDER_PRIVATE_TEST_MODE"); mode != "" {
		store, err := openSecurityStore(os.Getenv("COMMANDER_PRIVATE_TEST_HOME"), os.Getenv("COMMANDER_PRIVATE_TEST_STATE"), noCheckouts)
		if mode == "busy" {
			if store != nil {
				store.Close()
			}
			if !errors.Is(err, ErrStoreBusy) {
				t.Fatalf("expected busy, got %v", err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		// Deliberately omit Close; the operating system must release the lock
		// on process exit even if the service stops without cleanup.
		return
	}
	base := privateTestDirectory(t)
	home := filepath.Join(base, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	runChild := func(mode string) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSecurityStoreProcessLock$")
		cmd.Env = append(os.Environ(), "COMMANDER_PRIVATE_TEST_MODE="+mode, "COMMANDER_PRIVATE_TEST_HOME="+home, "COMMANDER_PRIVATE_TEST_STATE="+base)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child %s: %v: %s", mode, err, output)
		}
	}
	runChild("hold")
	store, err := openSecurityStore(home, base, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	runChild("busy")
}

func TestSecurityStoreReportsUncertainWrite(t *testing.T) {
	base := privateTestDirectory(t)
	home := filepath.Join(base, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	checks, failOn := 0, 0
	store, err := openSecurityStore(home, base, func() ([]string, error) {
		checks++
		if checks == failOn {
			return nil, errors.New("inventory failure")
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	checks, failOn = 0, 3 // post-rename validation
	if err := store.WriteAtomic("state", []byte("committed")); !errors.Is(err, ErrWriteUncertain) {
		t.Fatalf("expected uncertain write: %v", err)
	}
	failOn = 0
	data, err := store.Read("state", 100)
	if err != nil || string(data) != "committed" {
		t.Fatalf("read after uncertain write %q: %v", data, err)
	}
}
