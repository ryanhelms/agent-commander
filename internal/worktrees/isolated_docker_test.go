package worktrees

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestStandaloneCheckoutInIsolatedProcess(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_DOCKER_GATEWAY") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_DOCKER_GATEWAY=1 to exercise Docker isolation")
	}
	repo, source := makeRepository(t)
	dir, err := os.MkdirTemp("/tmp", "ac-standalone-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	checkout, err := PrepareStandalone(context.Background(), source, filepath.Join(dir, "worker"), "docker-worker")
	if err != nil {
		t.Fatal(err)
	}
	// The disposable fixture has no host/guest UID mapping. These permissions
	// are test setup, not the production ownership or access-control design.
	if err := filepath.WalkDir(checkout.Path, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		mode := os.FileMode(0666)
		if entry.IsDir() {
			mode = 0777
		}
		return os.Chmod(path, mode)
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "--network", "none", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--read-only", "--user", "65534:65534",
		"--tmpfs", "/tmp:rw,nosuid,nodev,noexec,mode=1777", "--mount", "type=bind,src="+checkout.Path+",dst=/workspace",
		"--env", "HOST_REPOSITORY="+source.Path,
		"golang:1.26-bookworm", "sh", "-ec", `
export HOME=/tmp GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
g() { git -C /workspace -c safe.directory=/workspace "$@"; }
[ ! -e "$HOST_REPOSITORY" ]
[ "$(g rev-parse --git-common-dir)" = .git ]
[ -z "$(g remote)" ]
[ "$(cat /workspace/shared)" = original ]
echo worker > /workspace/change
g add change
g -c user.name=Fixture -c user.email=fixture@example.test commit -qm worker
g status --porcelain | grep '^$' || [ -z "$(g status --porcelain)" ]
g bundle create /workspace/worker-return.bundle commander/docker-worker
`)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("isolated worker Git operations: %v\n%s", err, output)
	}
	worker, err := Source(context.Background(), checkout.Path)
	if err != nil || worker.Base == source.Base || VerifyRevision(context.Background(), checkout, worker.Base) != nil {
		t.Fatalf("guest commit was not valid for assignment: %+v, %v", worker, err)
	}
	bundle, err := os.ReadFile(filepath.Join(checkout.Path, "worker-return.bundle"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ReceiveStandalone(context.Background(), source, checkout, worker.Base, t.TempDir(), bytes.NewReader(bundle)); err != nil {
		t.Fatalf("receive isolated guest commit: %v", err)
	}
	actual, err := Source(context.Background(), source.Path)
	if err != nil || actual.Base != source.Base {
		t.Fatalf("guest changed host source: %+v, %v", actual, err)
	}
	candidate := repo.Prepare(context.Background(), source, "i-docker-worker", []string{worker.Base}, []string{"sh", "-c", "test -f change"})
	if candidate.Status != "tested" {
		t.Fatalf("could not prepare returned guest commit: %+v", candidate)
	}
}
