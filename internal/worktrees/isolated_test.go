package worktrees

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStandaloneCheckoutCopiesOnlySelectedHistory(t *testing.T) {
	repo, source := makeRepository(t)
	ctx := context.Background()
	if _, err := git(ctx, source.Path, "config", "credential.helper", "secret-helper-marker"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, source.Path, "checkout", "-b", "private-sibling"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, source.Path, "sibling-secret", "secret")
	if _, err := git(ctx, source.Path, "add", "sibling-secret"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, source.Path, "commit", "-m", "sibling commit"); err != nil {
		t.Fatal(err)
	}
	sibling, err := git(ctx, source.Path, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, source.Path, "checkout", "main"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, source.Path, "uncommitted-secret", "private")
	destination := filepath.Join(t.TempDir(), "worker")
	checkout, err := PrepareStandalone(ctx, source, destination, "worker-one")
	if err != nil {
		t.Fatal(err)
	}
	if checkout.Branch != "commander/worker-one" || checkout.Base != source.Base {
		t.Fatalf("unexpected checkout: %+v", checkout)
	}
	if _, err := os.Stat(filepath.Join(destination, ".git", "config")); err != nil {
		t.Fatalf("checkout lacks its own Git directory: %v", err)
	}
	config, err := os.ReadFile(filepath.Join(destination, ".git", "config"))
	if err != nil || strings.Contains(string(config), "secret-helper-marker") || strings.Contains(string(config), "example.test") {
		t.Fatalf("source config or remote leaked: %q, %v", config, err)
	}
	entries, err := os.ReadDir(destination)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".commander-pack-") || strings.HasPrefix(entry.Name(), ".commander-revisions-") {
			t.Fatalf("preparation left a transient file: %s", entry.Name())
		}
	}
	for _, name := range []string{"uncommitted-secret", "sibling-secret", ".git/objects/info/alternates"} {
		if _, err := os.Lstat(filepath.Join(destination, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected copied item %s: %v", name, err)
		}
	}
	if _, err := git(ctx, destination, "cat-file", "-e", sibling); err == nil {
		t.Fatal("unselected sibling commit was copied")
	}
	if _, err := git(ctx, destination, "config", "user.name", "Commander Test"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, destination, "config", "user.email", "qa@example.test"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, destination, "change", "isolated worker")
	revision, err := Commit(ctx, checkout, "worker change", []string{"change"})
	if err != nil || VerifyRevision(ctx, checkout, revision) != nil {
		t.Fatalf("standalone commit failed verification: %q %v", revision, err)
	}
	// Production transfer still needs authorization and lifecycle integration.
	bundle := filepath.Join(t.TempDir(), "worker.bundle")
	if _, err := git(ctx, destination, "bundle", "create", bundle, checkout.Branch); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if err := ReceiveStandalone(ctx, source, checkout, revision, t.TempDir(), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	candidate := repo.Prepare(ctx, source, "i-standalone", []string{revision}, []string{"sh", "-c", "test -f change"})
	if candidate.Status != "tested" {
		t.Fatalf("standalone commit was not compatible with integration: %+v", candidate)
	}
}

func TestStandaloneCheckoutRefusesUnprovenInputs(t *testing.T) {
	_, source := makeRepository(t)
	ctx := context.Background()
	parent := t.TempDir()
	subdir := filepath.Join(source.Path, "subdirectory")
	if err := os.Mkdir(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name                string
		source              Checkout
		destination, worker string
	}{
		{"invalid revision", Checkout{Path: source.Path, Base: "HEAD"}, filepath.Join(parent, "bad-revision"), "worker"},
		{"invalid worker", source, filepath.Join(parent, "bad-worker"), "../worker"},
		{"inside source", source, filepath.Join(source.Path, "nested"), "worker"},
		{"inside source from subdirectory", Checkout{Path: subdir, Base: source.Base}, filepath.Join(source.Path, "nested-from-child"), "worker"},
		{"inside common Git directory", source, filepath.Join(source.Path, ".git", "nested"), "worker"},
		{"existing destination", source, parent, "worker"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := PrepareStandalone(ctx, test.source, test.destination, test.worker); err == nil {
				t.Fatal("unsafe input was accepted")
			}
		})
	}
	alternates := filepath.Join(source.Path, ".git", "objects", "info", "alternates")
	if err := os.WriteFile(alternates, []byte("/tmp\n"), 0600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(parent, "alternate")
	if _, err := PrepareStandalone(ctx, source, destination, "worker"); err == nil {
		t.Fatal("alternate object store was accepted")
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("failed checkout was not removed: %v", err)
	}
	if err := os.Remove(alternates); err != nil {
		t.Fatal(err)
	}
	grafts := filepath.Join(source.Path, ".git", "info", "grafts")
	if err := os.WriteFile(grafts, []byte(source.Base+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareStandalone(ctx, source, filepath.Join(parent, "grafted"), "worker"); err == nil {
		t.Fatal("grafted history was accepted")
	}
	if err := os.Remove(grafts); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, source.Path, "config", "remote.origin.promisor", "true"); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareStandalone(ctx, source, filepath.Join(parent, "promisor"), "worker"); err == nil || !strings.Contains(err.Error(), "promisor repositories") {
		t.Fatalf("promisor repository was not explicitly rejected: %v", err)
	}
	if _, err := git(ctx, source.Path, "config", "--unset", "remote.origin.promisor"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, source.Path, "config", "extensions.partialClone", "origin"); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareStandalone(ctx, source, filepath.Join(parent, "partial"), "worker"); err == nil || !strings.Contains(err.Error(), "promisor repositories") {
		t.Fatalf("partial-clone repository was not explicitly rejected: %v", err)
	}
}

func TestStandaloneCheckoutFromLinkedWorktree(t *testing.T) {
	repo, source := makeRepository(t)
	ctx := context.Background()
	linked, err := repo.Create(ctx, source, "linked")
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := PrepareStandalone(ctx, linked, filepath.Join(t.TempDir(), "worker"), "standalone")
	if err != nil {
		t.Fatal(err)
	}
	actual, err := Source(ctx, checkout.Path)
	if err != nil || actual != checkout {
		t.Fatalf("standalone checkout from linked worktree: %+v, %v", actual, err)
	}
	if _, err := PrepareStandalone(ctx, linked, filepath.Join(source.Path, ".git", "nested"), "worker"); err == nil {
		t.Fatal("destination inside linked worktree's common Git directory was accepted")
	}
}

func TestStandaloneCheckoutRefusesShallowHistory(t *testing.T) {
	_, source := makeRepository(t)
	ctx := context.Background()
	parent := t.TempDir()
	shallow := filepath.Join(parent, "shallow")
	if _, err := git(ctx, parent, "clone", "--quiet", "--depth=1", "file://"+source.Path, shallow); err != nil {
		t.Fatal(err)
	}
	checkout, err := Source(ctx, shallow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareStandalone(ctx, checkout, filepath.Join(parent, "worker"), "worker"); err == nil || !strings.Contains(err.Error(), "shallow") {
		t.Fatalf("shallow repository was not explicitly rejected: %v", err)
	}
}

func TestStandaloneCheckoutDoesNotRunSourceHooksOrFilters(t *testing.T) {
	_, source := makeRepository(t)
	ctx := context.Background()
	marker := filepath.Join(t.TempDir(), "invoked")
	hooks := filepath.Join(t.TempDir(), "hooks")
	if err := os.Mkdir(hooks, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, source.Path, "config", "core.hooksPath", hooks); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, source.Path, "config", "filter.canary.smudge", "touch '"+marker+"'; cat"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, source.Path, ".gitattributes", "filtered filter=canary\n")
	writeFile(t, source.Path, "filtered", "payload")
	if _, err := git(ctx, source.Path, "add", ".gitattributes", "filtered"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, source.Path, "commit", "-m", "filter fixture"); err != nil {
		t.Fatal(err)
	}
	source, err := Source(ctx, source.Path)
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := PrepareStandalone(ctx, source, filepath.Join(t.TempDir(), "worker"), "worker")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatalf("source hook or filter ran: %v", err)
	}
	value, err := os.ReadFile(filepath.Join(checkout.Path, "filtered"))
	if err != nil || string(value) != "payload" {
		t.Fatalf("checkout filter changed selected file: %q %v", value, err)
	}
}
