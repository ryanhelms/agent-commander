package worktrees

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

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
	if err := ReceiveStandalone(ctx, target, wrongAssignment, revision, t.TempDir(), bytes.NewReader(bundle)); err == nil {
		t.Fatal("bundle for a different assignment branch was accepted")
	}
	if err := ReceiveStandalone(ctx, target, worker, target.Base, t.TempDir(), bytes.NewReader(bundle)); err == nil {
		t.Fatal("bundle with a different reported revision was accepted")
	}
	if err := ReceiveStandalone(ctx, target, worker, revision, target.Path, bytes.NewReader(bundle)); err == nil {
		t.Fatal("scratch inside the target checkout was accepted")
	}
	wrongAssignment.Base = "0000000000000000000000000000000000000000"
	if err := ReceiveStandalone(ctx, target, wrongAssignment, revision, t.TempDir(), bytes.NewReader(bundle)); err == nil {
		t.Fatal("assignment with a different base was accepted")
	}
	if err := ReceiveStandalone(ctx, target, worker, revision, t.TempDir(), bytes.NewReader(bundle)); err != nil {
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
			if err := ReceiveStandalone(ctx, target, worker, test.revision, t.TempDir(), bytes.NewReader(test.data)); err == nil {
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
