package worktrees

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/isolatedcontainer"
)

// This synthetic helper is invoked only by the opt-in Docker test. It makes a
// disposable guest commit and sends the actual producer's bytes over a local
// stream. The production launcher and authority remain unwired.
func TestGuestReturnContainerHelper(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-2] != "fixture-guest-return" {
		t.Skip("container-only synthetic helper")
	}
	base := os.Args[len(os.Args)-1]
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	guest := Checkout{Path: "/tmp/worker", Branch: "commander/docker-guest", Base: base}
	if err := os.WriteFile(filepath.Join(guest.Path, "guest-change"), []byte("container guest result\n"), 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, args := range [][]string{{"config", "user.name", "Fixture"}, {"config", "user.email", "fixture@example.test"}} {
		if _, err := git(ctx, guest.Path, args...); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	committed, err := CommitStandalone(ctx, guest, "guest change", []string{"guest-change"})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer listener.Close()
	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	server, err := listener.Accept()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	copyDone := make(chan error, 1)
	go func() { _, err := io.Copy(os.Stdout, server); copyDone <- err }()
	sink, err := NewStreamBundleSink(client)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	revision, err := ProduceStandalone(ctx, guest, "/tmp", sink)
	if err != nil || revision != committed {
		fmt.Fprintln(os.Stderr, "guest revision mismatch", err)
		os.Exit(1)
	}
	if err := client.(*net.TCPConn).CloseWrite(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := <-copyDone; err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	client.Close()
	server.Close()
	fmt.Fprintln(os.Stderr, "FIXTURE_REVISION="+revision)
	// Avoid the Go test runner's PASS output contaminating the binary stream.
	os.Exit(0)
}

func TestGuestReturnActualProducerInIsolatedProcess(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_DOCKER_GATEWAY") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_DOCKER_GATEWAY=1 to exercise Docker")
	}
	repo, source := makeRepository(t)
	dir, err := os.MkdirTemp("/tmp", "ac-guest-return-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	checkout, err := PrepareStandalone(context.Background(), source, filepath.Join(dir, "worker"), "docker-guest")
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(checkout.Path, "guest-fixture")
	buildCtx, buildCancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer buildCancel()
	build := exec.CommandContext(buildCtx, "go", "test", "-c", "-o", binary, ".")
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0", "GOPROXY=off", "GOSUMDB=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build synthetic guest helper: %v\n%s", err, out)
	}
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
		if path == binary {
			mode = 0755
		}
		return os.Chmod(path, mode)
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	socketOut, err := exec.CommandContext(ctx, docker, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}").Output()
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(socketOut)), "unix://") {
		t.Fatalf("local Docker context required: %v", err)
	}
	socket := strings.TrimPrefix(strings.TrimSpace(string(socketOut)), "unix://")
	imageOut, err := exec.CommandContext(ctx, docker, "image", "inspect", "golang:1.26-bookworm", "--format", "{{.Id}}").Output()
	if err != nil {
		t.Fatalf("cached fixture image required: %v", err)
	}
	image := strings.TrimSpace(string(imageOut))
	mount, err := filepath.EvalSymlinks(checkout.Path)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := os.CreateTemp(dir, "guest-bundle-")
	if err != nil {
		t.Fatal(err)
	}
	defer bundle.Close()
	log, err := os.CreateTemp(dir, "guest-log-")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	refs, err := git(ctx, source.Path, "show-ref")
	if err != nil {
		t.Fatal(err)
	}
	status, err := git(ctx, source.Path, "status", "--porcelain=v1")
	if err != nil {
		t.Fatal(err)
	}
	reservation, err := isolatedcontainer.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	cleanupFixtureContainer(t, docker, socket, reservation)
	checked := false
	outcome, runErr := isolatedcontainer.RunChecked(ctx, reservation, isolatedcontainer.Config{
		Docker: docker, Socket: socket, ImageID: image, Checkout: mount, Entrypoint: "/bin/sh", Stdout: bundle, Stderr: log,
		Command: []string{"-ec", `
[ "$(id -u)" = 65534 ]
grep -q '^CapEff:[[:space:]]*0000000000000000$' /proc/self/status
grep -q '^NoNewPrivs:[[:space:]]*1$' /proc/self/status
python3 -c 'import socket
s=socket.socket(); s.settimeout(1)
try: s.connect(("1.1.1.1",53))
except OSError: pass
else: raise SystemExit("network reachable")'
[ ! -e "$2" ]
mkdir /tmp/worker
cp -R /workspace/.git /tmp/worker/.git
cp /workspace/shared /tmp/worker/shared
exec /workspace/guest-fixture -test.run='^TestGuestReturnContainerHelper$' -- fixture-guest-return "$1"
`, "fixture", source.Base, source.Path},
	}, func(_ context.Context, observed isolatedcontainer.PreStart) error {
		checked = observed.Reservation == reservation && len(observed.ContainerID) == 64 && observed.ImageID == image
		if !checked {
			return errors.New("unexpected synthetic container identity")
		}
		return nil
	})
	if runErr != nil || outcome != isolatedcontainer.ConfirmedStopped || !checked {
		data, _ := os.ReadFile(log.Name())
		t.Fatalf("guest producer: %v %v checked=%v\n%s", outcome, runErr, checked, data)
	}
	remaining, err := exec.CommandContext(ctx, docker, "--host", "unix://"+socket, "ps", "-a", "--filter", "label=agentcommander.instance="+reservation, "--format", "{{.ID}}").Output()
	if err != nil || strings.TrimSpace(string(remaining)) != "" {
		t.Fatalf("synthetic container remains or cannot be checked: %q %v", remaining, err)
	}
	logBytes, err := os.ReadFile(log.Name())
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(logBytes))
	revision, ok := strings.CutPrefix(line, "FIXTURE_REVISION=")
	if !ok || !objectIDPattern.MatchString(revision) || revision == source.Base {
		t.Fatalf("bad synthetic guest revision: %q", line)
	}
	data, err := os.ReadFile(bundle.Name())
	if err != nil {
		t.Fatal(err)
	}
	if err := receiveStandaloneBytes(ctx, source, checkout, revision, t.TempDir(), data); err != nil {
		t.Fatalf("receive guest bundle: %v", err)
	}
	afterRefs, err := git(ctx, source.Path, "show-ref")
	if err != nil || afterRefs != refs {
		t.Fatalf("host refs changed: %v", err)
	}
	afterStatus, err := git(ctx, source.Path, "status", "--porcelain=v1")
	if err != nil || afterStatus != status {
		t.Fatalf("host status changed: %v", err)
	}
	current, err := Source(ctx, source.Path)
	if err != nil || current != source {
		t.Fatalf("host checkout changed: %+v %v", current, err)
	}
	candidate := repo.Prepare(ctx, source, "i-guest-docker", []string{revision}, []string{"sh", "-c", "test -f guest-change"})
	if candidate.Status != "tested" {
		t.Fatalf("guest bundle integration: %+v", candidate)
	}
}
