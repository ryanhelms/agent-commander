package gitinspect

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("/usr/bin/git", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git fixture: %v %s", err, output)
	}
}

func TestInspectUsesSelectedProviderParser(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	checkout := filepath.Join(base, "checkout")
	git(t, "init", "-q", checkout)
	git(t, "-C", checkout, "remote", "add", "origin", "https://gitlab.example/team/group/project.git")
	parse := func(origin string) (string, error) {
		u, err := url.Parse(origin)
		if err != nil || u.Scheme != "https" || u.Host != "gitlab.example" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", ErrInvalid
		}
		return strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), ".git"), nil
	}
	result, err := Inspect(context.Background(), checkout, parse)
	if err != nil || result.Locator != "team/group/project" {
		t.Fatalf("provider-specific inspection %q: %v", result.Locator, err)
	}
	if _, err := InspectGitHub(context.Background(), checkout); err == nil {
		t.Fatal("GitHub parser accepted another provider")
	}
	for _, bad := range []string{"", "https://secret@example/repo", "/absolute", "team/../repo", "team/repo?token=secret", "team/has space"} {
		if _, err := Inspect(context.Background(), checkout, func(string) (string, error) { return bad, nil }); err == nil {
			t.Errorf("accepted unsafe locator %q", bad)
		}
	}
}

func TestInspectRegularAndLinkedWorktrees(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	checkout, linked := filepath.Join(base, "checkout"), filepath.Join(base, "linked")
	git(t, "init", "-q", checkout)
	git(t, "-C", checkout, "remote", "add", "origin", "https://github.com/Acme/Widgets.git")
	git(t, "-C", checkout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-qm", "initial")
	git(t, "-C", checkout, "worktree", "add", "-q", "--detach", linked)
	regular, err := InspectGitHub(context.Background(), checkout)
	if err != nil {
		t.Fatal(err)
	}
	worktree, err := InspectGitHub(context.Background(), linked)
	if err != nil {
		t.Fatal(err)
	}
	if regular.Locator != "acme/widgets" || worktree.Locator != regular.Locator || regular.CommonDir != worktree.CommonDir || regular.GitDir == worktree.GitDir {
		t.Fatalf("incorrect linked worktree inspection: %+v %+v", regular, worktree)
	}
	again, err := InspectGitHub(context.Background(), linked)
	if err != nil || !worktree.SameCheckout(again) {
		t.Fatalf("unchanged checkout did not match: %v", err)
	}
	if !worktree.SameWorktree(again) || worktree.SameWorktree(regular) {
		t.Fatal("worktree identity did not distinguish linked checkout")
	}
	git(t, "-C", linked, "remote", "set-url", "origin", "https://github.com/Acme/Changed.git")
	changed, err := InspectGitHub(context.Background(), linked)
	if err != nil || worktree.SameCheckout(changed) {
		t.Fatalf("changed origin matched: %v", err)
	}
}

func TestInspectCaseAliasUsesSameWorktreeIdentity(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	checkout, alias := filepath.Join(base, "casecheckout"), filepath.Join(base, "CASECHECKOUT")
	git(t, "init", "-q", checkout)
	git(t, "-C", checkout, "remote", "add", "origin", "https://github.com/acme/repo")
	first, err := os.Stat(checkout)
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.Stat(alias)
	if os.IsNotExist(err) {
		t.Skip("filesystem is case-sensitive")
	}
	if err != nil || !os.SameFile(first, second) {
		t.Skip("case alias does not identify the same checkout")
	}
	a, err := InspectGitHub(context.Background(), checkout)
	if err != nil {
		t.Fatal(err)
	}
	b, err := InspectGitHub(context.Background(), alias)
	if err != nil {
		t.Fatal(err)
	}
	if !a.SameWorktree(b) || a.SameCheckout(b) {
		t.Fatal("case alias identity was not distinguished from its spelling")
	}
}

func TestInspectRejectsUnsafeOriginAndAliases(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	checkout := filepath.Join(base, "checkout")
	git(t, "init", "-q", checkout)
	git(t, "-C", checkout, "remote", "add", "origin", "https://token@github.com/acme/repo")
	if _, err := InspectGitHub(context.Background(), checkout); err == nil {
		t.Fatal("accepted credential-bearing origin")
	}
	git(t, "-C", checkout, "remote", "set-url", "origin", "https://github.com/acme/repo")
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(checkout, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectGitHub(context.Background(), alias); err == nil {
		t.Fatal("accepted noncanonical alias")
	}
	git(t, "-C", checkout, "config", "--add", "remote.origin.url", "https://github.com/acme/other")
	if _, err := InspectGitHub(context.Background(), checkout); err == nil {
		t.Fatal("accepted multiple origins")
	}
}
