package worktrees

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/isolatedcontainer"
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
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	socketOutput, err := exec.CommandContext(ctx, docker, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}").Output()
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(socketOutput)), "unix://") {
		t.Fatalf("local Docker context required: %v", err)
	}
	imageOutput, err := exec.CommandContext(ctx, docker, "image", "inspect", "golang:1.26-bookworm", "--format", "{{.Id}}").Output()
	if err != nil {
		t.Fatalf("cached fixture image required: %v", err)
	}
	mount, err := filepath.EvalSymlinks(checkout.Path)
	if err != nil {
		t.Fatal(err)
	}
	output, err := os.CreateTemp(dir, "container-output-")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	reservation, err := isolatedcontainer.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := isolatedcontainer.Run(ctx, reservation, isolatedcontainer.Config{
		Docker: docker, Socket: strings.TrimPrefix(strings.TrimSpace(string(socketOutput)), "unix://"),
		ImageID: strings.TrimSpace(string(imageOutput)), Checkout: mount, Entrypoint: "/bin/sh", Stdout: output, Stderr: output,
		Command: []string{"-ec", `
export HOME=/tmp GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
g() { git -C /workspace -c safe.directory=/workspace "$@"; }
[ "$(id -u)" = 65534 ]
grep -q '^CapEff:[[:space:]]*0000000000000000$' /proc/self/status
grep -q '^NoNewPrivs:[[:space:]]*1$' /proc/self/status
if (echo denied > /bin/commander-probe) 2>/dev/null; then exit 3; fi
python3 -c 'import socket
s=socket.socket(); s.settimeout(1)
try: s.connect(("1.1.1.1",53))
except OSError: pass
else: raise SystemExit("network reachable")'
[ ! -e "$1" ]
[ "$(g rev-parse --git-common-dir)" = .git ]
[ -z "$(g remote)" ]
[ "$(cat /workspace/shared)" = original ]
echo worker > /workspace/change
g add change
g -c user.name=Fixture -c user.email=fixture@example.test commit -qm worker
g status --porcelain | grep '^$' || [ -z "$(g status --porcelain)" ]
g bundle create /workspace/worker-return.bundle commander/docker-worker
		`, "fixture", source.Path},
	})
	if err != nil || outcome != isolatedcontainer.ConfirmedStopped {
		data, _ := os.ReadFile(output.Name())
		t.Fatalf("isolated worker Git operations: outcome=%v err=%v\n%s", outcome, err, data)
	}
	worker, err := Source(context.Background(), checkout.Path)
	if err != nil || worker.Base == source.Base || VerifyRevision(context.Background(), checkout, worker.Base) != nil {
		t.Fatalf("guest commit was not valid for assignment: %+v, %v", worker, err)
	}
	bundle, err := os.ReadFile(filepath.Join(checkout.Path, "worker-return.bundle"))
	if err != nil {
		t.Fatal(err)
	}
	if err := receiveStandaloneBytes(context.Background(), source, checkout, worker.Base, t.TempDir(), bundle); err != nil {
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
