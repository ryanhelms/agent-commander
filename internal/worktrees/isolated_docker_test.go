package worktrees

import (
	"bufio"
	"context"
	"errors"
	"fmt"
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
	cleanupFixtureContainer(t, docker, strings.TrimPrefix(strings.TrimSpace(string(socketOutput)), "unix://"), reservation)
	checked := false
	outcome, err := isolatedcontainer.RunChecked(ctx, reservation, isolatedcontainer.Config{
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
	}, func(_ context.Context, observed isolatedcontainer.PreStart) error {
		checked = observed.Reservation == reservation && len(observed.ContainerID) == 64 && observed.ImageID == strings.TrimSpace(string(imageOutput))
		if !checked {
			return errors.New("fixture observed unexpected container identity")
		}
		return nil
	})
	if err != nil || outcome != isolatedcontainer.ConfirmedStopped {
		data, _ := os.ReadFile(output.Name())
		t.Fatalf("isolated worker Git operations: outcome=%v err=%v\n%s", outcome, err, data)
	}
	if !checked {
		t.Fatal("fixture pre-start check did not run")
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
	for _, cancelStream := range []bool{false, true} {
		name := "attached_stream"
		if cancelStream {
			name = "attached_stream_cancellation"
		}
		t.Run(name, func(t *testing.T) {
			testIsolatedContainerStream(t, docker, strings.TrimPrefix(strings.TrimSpace(string(socketOutput)), "unix://"), strings.TrimSpace(string(imageOutput)), mount, cancelStream)
		})
	}
}

func testIsolatedContainerStream(t *testing.T, docker, socket, image, mount string, cancelStream bool) {
	t.Helper()
	reservation, err := isolatedcontainer.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	cleanupFixtureContainer(t, docker, socket, reservation)
	inRead, inWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer inRead.Close()
	defer inWrite.Close()
	outRead, outWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer outRead.Close()
	defer outWrite.Close()
	deadline := time.Now().Add(20 * time.Second)
	if err := inWrite.SetWriteDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if err := outRead.SetReadDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	parent, stopDeadline := context.WithDeadline(context.Background(), deadline)
	defer stopDeadline()
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	type result struct {
		outcome isolatedcontainer.Outcome
		err     error
	}
	done := make(chan result, 1)
	go func() {
		outcome, err := isolatedcontainer.Run(ctx, reservation, isolatedcontainer.Config{
			Docker: docker, Socket: socket, ImageID: image, Checkout: mount, Entrypoint: "/bin/sh",
			Stdin: inRead, Stdout: outWrite, Command: []string{"-ec", `
[ "$(id -u)" = 65534 ]
printf 'READY\n'
IFS= read -r value
[ "$value" = synthetic ]
printf 'ACK:%s\n' "$value"
IFS= read -r ignored || true
`},
		})
		done <- result{outcome, err}
	}()
	reader := bufio.NewReader(outRead)
	if line, err := reader.ReadString('\n'); err != nil || line != "READY\n" {
		t.Fatalf("guest readiness: %q %v", line, err)
	}
	if _, err := fmt.Fprintln(inWrite, "synthetic"); err != nil {
		t.Fatal(err)
	}
	if line, err := reader.ReadString('\n'); err != nil || line != "ACK:synthetic\n" {
		t.Fatalf("guest reply: %q %v", line, err)
	}
	var revoked error
	if cancelStream {
		revoked = errors.New("fixture cancellation")
		cancel(revoked)
	} else if err := inWrite.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if cancelStream {
			if got.outcome != isolatedcontainer.Unknown || !errors.Is(got.err, context.Canceled) || !errors.Is(got.err, revoked) {
				t.Fatalf("canceled stream: %v %v", got.outcome, got.err)
			}
		} else if got.outcome != isolatedcontainer.ConfirmedStopped || got.err != nil {
			t.Fatalf("completed stream: %v %v", got.outcome, got.err)
		}
	case <-parent.Done():
		t.Fatal("container runner did not return")
	}
	for _, file := range []*os.File{inRead, outWrite} {
		if _, err := file.Stat(); err != nil {
			t.Fatalf("runner closed caller-owned descriptor: %v", err)
		}
	}
}

// Best-effort cleanup is restricted to this fixture's exact name, label and
// full Docker ID. It cannot establish absence after a daemon outage.
func cleanupFixtureContainer(t *testing.T, docker, socket, reservation string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		name := "commander-isolated-" + reservation
		args := []string{"--host", "unix://" + socket, "inspect", "--format", `{{.Id}} {{index .Config.Labels "agentcommander.instance"}}`, name}
		out, err := exec.CommandContext(ctx, docker, args...).Output()
		fields := strings.Fields(string(out))
		if err != nil || len(fields) != 2 || len(fields[0]) != 64 || fields[1] != reservation {
			return
		}
		for _, c := range fields[0] {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return
			}
		}
		_ = exec.CommandContext(ctx, docker, "--host", "unix://"+socket, "rm", "-f", fields[0]).Run()
	})
}
