package worktrees

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func guestCommitFixture(t *testing.T) Checkout {
	t.Helper()
	_, source := makeRepository(t)
	worker, err := PrepareStandalone(context.Background(), source, filepath.Join(t.TempDir(), "worker"), "commit-guest")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"config", "user.name", "Guest"}, {"config", "user.email", "guest@example.test"}} {
		if _, err := git(context.Background(), worker.Path, args...); err != nil {
			t.Fatal(err)
		}
	}
	return worker
}

func TestGuestCommitSelectedFilesPreservesOtherChanges(t *testing.T) {
	worker := guestCommitFixture(t)
	for _, name := range []string{"selected", "unselected", "prestaged"} {
		writeFile(t, worker.Path, name, name)
	}
	if _, err := git(context.Background(), worker.Path, "add", "--", "prestaged"); err != nil {
		t.Fatal(err)
	}
	revision, err := CommitStandalone(guestContext(t), worker, "selected change", []string{"selected"})
	if err != nil || revision == worker.Base {
		t.Fatalf("commit: %s %v", revision, err)
	}
	committed, err := git(context.Background(), worker.Path, "show", "--format=", "--name-only", revision)
	if err != nil || committed != "selected" {
		t.Fatalf("unexpected committed paths: %q %v", committed, err)
	}
	staged, err := git(context.Background(), worker.Path, "diff", "--cached", "--name-only")
	if err != nil || staged != "prestaged" {
		t.Fatalf("unexpected staged paths: %q %v", staged, err)
	}
	status, err := git(context.Background(), worker.Path, "status", "--porcelain=v1")
	if err != nil || !strings.Contains(status, "A  prestaged") || !strings.Contains(status, "?? unselected") {
		t.Fatalf("other changes lost: %q %v", status, err)
	}
	same, err := CommitStandalone(guestContext(t), worker, "no change", []string{"selected"})
	if err != nil || same != revision {
		t.Fatalf("no-change commit: %s %v", same, err)
	}
}

func TestGuestCommitRejectsInvalidAssignmentAndPaths(t *testing.T) {
	worker := guestCommitFixture(t)
	writeFile(t, worker.Path, "selected", "data")
	wrongBranch := worker
	wrongBranch.Branch = "commander/other"
	wrongBase := worker
	wrongBase.Base = strings.Repeat("0", len(worker.Base))
	relative := worker
	relative.Path = "relative"
	subdirectory := worker
	subdirectory.Path = filepath.Join(worker.Path, "subdir")
	if err := os.Mkdir(subdirectory.Path, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		assignment Checkout
		message    string
		files      []string
	}{
		{"branch", wrongBranch, "msg", []string{"selected"}},
		{"base", wrongBase, "msg", []string{"selected"}},
		{"relative-checkout", relative, "msg", []string{"selected"}},
		{"subdirectory", subdirectory, "msg", []string{"selected"}},
		{"absolute-path", worker, "msg", []string{"/tmp/file"}},
		{"parent-path", worker, "msg", []string{"../file"}},
		{"empty-path", worker, "msg", []string{""}},
		{"no-files", worker, "msg", nil},
		{"no-message", worker, " ", []string{"selected"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := CommitStandalone(guestContext(t), tc.assignment, tc.message, tc.files); err == nil {
				t.Fatal("accepted invalid assignment or selection")
			}
			current, err := Source(context.Background(), worker.Path)
			if err != nil || current.Base != worker.Base {
				t.Fatalf("HEAD changed: %+v %v", current, err)
			}
			staged, err := git(context.Background(), worker.Path, "diff", "--cached", "--name-only")
			if err != nil || staged != "" {
				t.Fatalf("index changed: %q %v", staged, err)
			}
		})
	}
	if _, err := CommitStandalone(context.Background(), worker, "msg", []string{"selected"}); err == nil {
		t.Fatal("accepted missing deadline")
	}
}

func TestGuestCommitCancellationDuringGit(t *testing.T) {
	worker := guestCommitFixture(t)
	writeFile(t, worker.Path, "selected", "data")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
	script := "#!/bin/sh\nfor arg in \"$@\"; do\nif [ \"$arg\" = add ]; then : > " + quote(ready) + "; exec /bin/sleep 30; fi\ndone\nexec " + quote(realGit) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithCancelCause(guestContext(t))
	defer cancel(nil)
	cause := errors.New("synthetic lease ended")
	done := make(chan error, 1)
	go func() { _, err := CommitStandalone(ctx, worker, "msg", []string{"selected"}); done <- err }()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			cancel(cause)
			t.Fatal(err)
		}
		select {
		case err := <-done:
			t.Fatalf("commit returned before barrier: %v", err)
		case <-timer.C:
			cancel(cause)
			<-done
			t.Fatal("git add barrier timed out")
		case <-tick.C:
		}
	}
	cancel(cause)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
			t.Fatalf("cancellation: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled git add did not return")
	}
	current, err := Source(context.Background(), worker.Path)
	if err != nil || current.Base != worker.Base {
		t.Fatalf("HEAD changed at blocked add: %+v %v", current, err)
	}
}
