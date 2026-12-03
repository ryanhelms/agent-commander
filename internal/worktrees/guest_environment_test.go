package worktrees

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The filter is synthetic and runs only against a disposable local repository.
// A future isolated guest must still prevent access to host files and secrets.
func TestGuestCommitDoesNotInheritCredentialsOrExposeFilterStderr(t *testing.T) {
	worker := guestCommitFixture(t)
	dir := t.TempDir()
	observed := filepath.Join(dir, "environment")
	filter := filepath.Join(dir, "filter")
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
	fixtureValue := t.Name() + "-synthetic-value"
	const marker = "fixture-untrusted-filter-stderr"
	script := "#!/bin/sh\n/usr/bin/env > " + quote(observed) + "\nprintf '%s\\n' " + quote(marker) + " >&2\nexit 1\n"
	if err := os.WriteFile(filter, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"config", "filter.fixture.clean", quote(filter)}, {"config", "filter.fixture.required", "true"}} {
		if _, err := git(context.Background(), worker.Path, args...); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, worker.Path, ".gitattributes", "selected filter=fixture\n")
	writeFile(t, worker.Path, "selected", "synthetic content")
	for _, name := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "AWS_SECRET_ACCESS_KEY", "SSH_AUTH_SOCK", "HTTP_PROXY", "FIXTURE_GUEST_TOKEN"} {
		t.Setenv(name, fixtureValue)
	}
	_, err := CommitStandalone(guestContext(t), worker, "test", []string{"selected"})
	if err == nil {
		t.Fatal("failing filter was accepted")
	}
	if strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), fixtureValue) {
		t.Fatalf("guest filter data leaked through error: %v", err)
	}
	env, readErr := os.ReadFile(observed)
	if readErr != nil {
		t.Fatalf("filter did not run: %v", readErr)
	}
	if bytes.Contains(env, []byte(fixtureValue)) {
		t.Fatal("filter inherited synthetic credentials")
	}
	for _, name := range []string{"OPENAI_API_KEY=", "ANTHROPIC_API_KEY=", "AWS_SECRET_ACCESS_KEY=", "SSH_AUTH_SOCK=", "HTTP_PROXY=", "FIXTURE_GUEST_TOKEN="} {
		if bytes.Contains(env, []byte(name)) {
			t.Fatalf("filter inherited %s", name)
		}
	}
	pathOK := false
	for _, line := range strings.Split(string(env), "\n") {
		if strings.HasPrefix(line, "PATH=") {
			value := strings.TrimPrefix(line, "PATH=")
			pathOK = value == "/usr/bin:/bin" || strings.HasSuffix(value, ":/usr/bin:/bin")
		}
	}
	if !pathOK {
		t.Fatal("filter did not receive the fixed Git child PATH")
	}
}

func TestGuestReturnDoesNotExposeGitStderr(t *testing.T) {
	_, _, worker, _ := guestFixture(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	const marker = "fixture-untrusted-bundle-stderr"
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
	script := "#!/bin/sh\nfor arg in \"$@\"; do\nif [ \"$arg\" = bundle ]; then printf '%s\\n' " + quote(marker) + " >&2; exit 7; fi\ndone\nexec " + quote(realGit) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var result bytes.Buffer
	_, err = ProduceStandalone(guestContext(t), worker, t.TempDir(), guestSinkFunc(func(_ context.Context, p []byte) (int, error) { return result.Write(p) }))
	if err == nil || strings.Contains(err.Error(), marker) {
		t.Fatalf("unexpected error or guest stderr leaked: %v", err)
	}
	if result.Len() != 0 {
		t.Fatal("bundle bytes sent after Git failed")
	}
}
