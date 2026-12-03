package worktrees

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testMemoryBundle struct{ *bytes.Reader }

func (b testMemoryBundle) ReadContext(ctx context.Context, p []byte) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return b.Read(p)
}

func receiveStandaloneBytes(ctx context.Context, target, assignment Checkout, revision, scratch string, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return ReceiveStandalone(ctx, target, assignment, revision, scratch, testMemoryBundle{bytes.NewReader(data)})
}

func standaloneBundle(t *testing.T, checkout Checkout) ([]byte, string) {
	t.Helper()
	ctx := context.Background()
	revision, err := git(ctx, checkout.Path, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "return.bundle")
	if _, err := git(ctx, checkout.Path, "bundle", "create", bundle, checkout.Branch); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	return data, revision
}

func TestReceiveStandalonePreservesHostUntilIntegration(t *testing.T) {
	repo, target := makeRepository(t)
	ctx := context.Background()
	worker, err := PrepareStandalone(ctx, target, filepath.Join(t.TempDir(), "worker"), "worker-one")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"config", "user.name", "Worker"}, {"config", "user.email", "worker@example.test"}} {
		if _, err := git(ctx, worker.Path, args...); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, worker.Path, "change", "standalone change")
	revision, err := Commit(ctx, worker, "worker change", []string{"change"})
	if err != nil {
		t.Fatal(err)
	}
	bundle, actual := standaloneBundle(t, worker)
	if actual != revision {
		t.Fatal("bundle fixture has the wrong revision")
	}
	refs, err := git(ctx, target.Path, "show-ref")
	if err != nil {
		t.Fatal(err)
	}
	status, err := git(ctx, target.Path, "status", "--porcelain=v1")
	if err != nil {
		t.Fatal(err)
	}
	wrongAssignment := worker
	wrongAssignment.Branch = "commander/other-worker"
	if err := receiveStandaloneBytes(ctx, target, wrongAssignment, revision, t.TempDir(), bundle); err == nil {
		t.Fatal("bundle for a different assignment branch was accepted")
	}
	if err := receiveStandaloneBytes(ctx, target, worker, target.Base, t.TempDir(), bundle); err == nil {
		t.Fatal("bundle with a different reported revision was accepted")
	}
	if err := receiveStandaloneBytes(ctx, target, worker, revision, target.Path, bundle); err == nil {
		t.Fatal("scratch inside the target checkout was accepted")
	}
	wrongAssignment.Base = "0000000000000000000000000000000000000000"
	if err := receiveStandaloneBytes(ctx, target, wrongAssignment, revision, t.TempDir(), bundle); err == nil {
		t.Fatal("assignment with a different base was accepted")
	}
	if err := receiveStandaloneBytes(ctx, target, worker, revision, t.TempDir(), bundle); err != nil {
		t.Fatalf("receive worker commit: %v", err)
	}
	afterRefs, err := git(ctx, target.Path, "show-ref")
	if err != nil || refs != afterRefs {
		t.Fatalf("host refs changed: %q -> %q, %v", refs, afterRefs, err)
	}
	afterStatus, err := git(ctx, target.Path, "status", "--porcelain=v1")
	if err != nil || status != afterStatus {
		t.Fatalf("host checkout or index changed: %q -> %q, %v", status, afterStatus, err)
	}
	current, err := Source(ctx, target.Path)
	if err != nil || current != target {
		t.Fatalf("host checkout changed: %+v, %v", current, err)
	}
	candidate := repo.Prepare(ctx, target, "i-received", []string{revision}, []string{"sh", "-c", "test -f change"})
	if candidate.Status != "tested" {
		t.Fatalf("existing integration rejected received commit: %+v", candidate)
	}
	current, err = Source(ctx, target.Path)
	if err != nil || current != target {
		t.Fatalf("preparation moved the host checkout: %+v, %v", current, err)
	}
}

func TestReceiveStandaloneRejectsForeignAndNonDescendant(t *testing.T) {
	_, target := makeRepository(t)
	ctx := context.Background()
	worker, err := PrepareStandalone(ctx, target, filepath.Join(t.TempDir(), "worker"), "worker-one")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"config", "user.name", "Worker"}, {"config", "user.email", "worker@example.test"}} {
		if _, err := git(ctx, worker.Path, args...); err != nil {
			t.Fatal(err)
		}
	}
	// An orphan branch reuses the assigned branch name but is not a
	// descendant, even though it came from the worker's Git directory.
	for _, args := range [][]string{{"checkout", "--orphan", "unrelated"}, {"rm", "-rf", "."}, {"commit", "--allow-empty", "-m", "unrelated"}, {"branch", "-D", worker.Branch}, {"branch", "-m", worker.Branch}} {
		if _, err := git(ctx, worker.Path, args...); err != nil {
			t.Fatal(err)
		}
	}
	nonDescendant, nonDescendantRev := standaloneBundle(t, worker)
	_, foreign := makeRepository(t)
	if _, err := git(ctx, foreign.Path, "checkout", "--orphan", "foreign-root"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, foreign.Path, "rm", "-rf", "."); err != nil {
		t.Fatal(err)
	}
	writeFile(t, foreign.Path, "foreign", "unrelated")
	if _, err := git(ctx, foreign.Path, "add", "foreign"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, foreign.Path, "commit", "-m", "foreign"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, foreign.Path, "checkout", "-b", worker.Branch); err != nil {
		t.Fatal(err)
	}
	foreign.Branch = worker.Branch
	foreignBundle, foreignRev := standaloneBundle(t, foreign)
	refs, err := git(ctx, target.Path, "show-ref")
	if err != nil {
		t.Fatal(err)
	}
	status, err := git(ctx, target.Path, "status", "--porcelain=v1")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		data     []byte
		revision string
	}{
		{"non-descendant", nonDescendant, nonDescendantRev},
		{"foreign", foreignBundle, foreignRev},
		{"corrupt", []byte("not a bundle"), nonDescendantRev},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := receiveStandaloneBytes(ctx, target, worker, test.revision, t.TempDir(), test.data); err == nil {
				t.Fatal("invalid bundle was accepted")
			}
			if _, err := git(ctx, target.Path, "cat-file", "-e", test.revision); err == nil {
				t.Fatal("rejected revision was imported into host")
			}
		})
	}
	afterRefs, err := git(ctx, target.Path, "show-ref")
	if err != nil || refs != afterRefs {
		t.Fatalf("rejected bundles changed refs: %q -> %q, %v", refs, afterRefs, err)
	}
	afterStatus, err := git(ctx, target.Path, "status", "--porcelain=v1")
	if err != nil || status != afterStatus {
		t.Fatalf("rejected bundles changed the checkout or index: %q -> %q, %v", status, afterStatus, err)
	}
	current, err := Source(ctx, target.Path)
	if err != nil || current != target {
		t.Fatalf("rejected bundles changed the target checkout: %+v, %v", current, err)
	}
}

func TestReceiveStandaloneValidatesAllNewCommitHistory(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		for _, scenario := range []string{"unrelated-merge", "pre-base-fork", "nested-unrelated", "valid-merge", "existing-ancestor-parent", "unchanged-base"} {
			t.Run(format+"/"+scenario, func(t *testing.T) {
				ctx := context.Background()
				path := t.TempDir()
				if _, err := git(ctx, path, "init", "-b", "main", "--object-format="+format); err != nil {
					if format == "sha256" {
						t.Skipf("Git does not support SHA-256 repositories: %v", err)
					}
					t.Fatal(err)
				}
				run := func(dir string, args ...string) string {
					t.Helper()
					out, err := git(ctx, dir, args...)
					if err != nil {
						t.Fatalf("git %v: %v", args, err)
					}
					return out
				}
				run(path, "config", "user.name", "Commander Test")
				run(path, "config", "user.email", "qa@example.test")
				run(path, "commit", "--allow-empty", "-m", "existing ancestor")
				ancestor := run(path, "rev-parse", "HEAD")
				run(path, "commit", "--allow-empty", "-m", "recorded base")
				target, err := Source(ctx, path)
				if err != nil {
					t.Fatal(err)
				}
				worker, err := PrepareStandalone(ctx, target, filepath.Join(t.TempDir(), "worker"), "worker-one")
				if err != nil {
					t.Fatal(err)
				}
				run(worker.Path, "config", "user.name", "Worker")
				run(worker.Path, "config", "user.email", "worker@example.test")
				tree := run(worker.Path, "rev-parse", target.Base+"^{tree}")
				var introduced []string
				commit := func(message string, parents ...string) string {
					t.Helper()
					args := []string{"commit-tree", tree, "-m", message}
					for _, parent := range parents {
						args = append(args, "-p", parent)
					}
					id := run(worker.Path, args...)
					introduced = append(introduced, id)
					return id
				}
				revision := target.Base
				reject := false
				switch scenario {
				case "unrelated-merge":
					left := commit("worker change", target.Base)
					foreign := commit("unrelated root")
					revision, reject = commit("merge unrelated root", left, foreign), true
				case "pre-base-fork":
					left := commit("worker change", target.Base)
					fork := commit("fork from prior ancestor", ancestor)
					revision, reject = commit("merge prior fork", left, fork), true
				case "nested-unrelated":
					left := commit("worker change", target.Base)
					foreign := commit("unrelated root")
					merge := commit("nested merge", left, foreign)
					revision, reject = commit("after nested merge", merge), true
				case "valid-merge":
					left := commit("worker left", target.Base)
					right := commit("worker right", target.Base)
					revision = commit("merge worker branches", left, right)
				case "existing-ancestor-parent":
					left := commit("worker change", target.Base)
					revision = commit("merge existing ancestor", left, ancestor)
				}
				// Every adversarial merge still passes the old base-ancestry check.
				run(worker.Path, "merge-base", "--is-ancestor", target.Base, revision)
				run(worker.Path, "update-ref", "refs/heads/"+worker.Branch, revision)
				bundle, actual := standaloneBundle(t, worker)
				if actual != revision {
					t.Fatal("bundle fixture has the wrong revision")
				}
				for _, id := range introduced {
					if _, err := git(ctx, target.Path, "cat-file", "-e", id); err == nil {
						t.Fatal("test commit already exists in the host")
					}
				}
				err = receiveStandaloneBytes(ctx, target, worker, revision, t.TempDir(), bundle)
				if reject {
					if err == nil || !strings.Contains(err.Error(), "history introduces commits outside the recorded base") {
						t.Fatalf("expected an out-of-base history error, got %v", err)
					}
					for _, id := range introduced {
						if _, err := git(ctx, target.Path, "cat-file", "-e", id); err == nil {
							t.Fatal("rejected bundle imported a new commit into the host")
						}
					}
				} else if err != nil {
					t.Fatalf("valid worker history rejected: %v", err)
				} else if _, err := git(ctx, target.Path, "cat-file", "-e", revision); err != nil {
					t.Fatalf("accepted revision was not imported: %v", err)
				}
			})
		}
	}
}
