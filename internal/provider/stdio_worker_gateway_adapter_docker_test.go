package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/isolatedcontainer"
	"agentcommander/internal/service"
)

// The attached transport and admission callback are fixture-only: they do not
// authenticate the container, establish current policy, or launch a worker.
func TestStdioWorkerGatewayThroughContainerAdapter(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_DOCKER_GATEWAY") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_DOCKER_GATEWAY=1 to exercise Docker isolation")
	}
	dir, err := os.MkdirTemp("/tmp", "ac-gateway-attach-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	project, private := filepath.Join(dir, "fixture"), filepath.Join(dir, "private")
	if err := os.Mkdir(project, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(private, 0700); err != nil {
		t.Fatal(err)
	}
	// This checkout and binary are disposable test data outside the source
	// checkout; no real user credentials enter the container.
	binary := filepath.Join(project, "agentctl")
	build := exec.Command("go", "build", "-o", binary, "../../cmd/agentctl")
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fixture gateway: %v\n%s", err, output)
	}
	if err := os.Chmod(binary, 0755); err != nil {
		t.Fatal(err)
	}
	ownerSocket := filepath.Join(private, "owner.sock")
	listener, err := net.Listen("unix", ownerSocket)
	if err != nil {
		t.Fatal(err)
	}
	launcher := forwardProcessLauncher{started: make(chan service.LaunchSpec, 1)}
	handler, err := service.New(private, launcher)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	body, _ := json.Marshal(map[string]string{"path": project, "task": "synthetic attached gateway fixture"})
	response, err := forwardSocketClient(ownerSocket).Post("http://commander/v1/runs", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("create fixture run: %d", response.StatusCode)
	}
	var worker service.LaunchSpec
	select {
	case worker = <-launcher.started:
	case <-time.After(5 * time.Second):
		t.Fatal("fixture worker not reserved")
	}
	var admitted atomic.Bool
	admitted.Store(true)
	gateway, err := NewAuthorizedStdioWorkerGateway(ownerSocket, worker.Token, gatewayAdmissionFunc(func(ctx context.Context, _ WorkerGatewayRequest) error {
		if !admitted.Load() {
			return errors.New("fixture admission revoked")
		}
		return ctx.Err()
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer gateway.Close()
	parent, stopDeadline := context.WithTimeout(context.Background(), 40*time.Second)
	defer stopDeadline()
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	socketOutput, err := exec.CommandContext(ctx, docker, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}").Output()
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(socketOutput)), "unix://") {
		t.Fatalf("local Docker context required: %v", err)
	}
	socket := strings.TrimPrefix(strings.TrimSpace(string(socketOutput)), "unix://")
	imageOutput, err := exec.CommandContext(ctx, docker, "image", "inspect", "golang:1.26-bookworm", "--format", "{{.Id}}").Output()
	if err != nil {
		t.Fatalf("cached fixture image required: %v", err)
	}
	reservation, err := isolatedcontainer.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	name := "commander-isolated-" + reservation
	// Only remove a container whose full ID and unique fixture label match.
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		out, err := exec.CommandContext(cleanup, docker, "--host", "unix://"+socket, "inspect", "--format", `{{.Id}} {{index .Config.Labels "agentcommander.instance"}}`, name).Output()
		fields := strings.Fields(string(out))
		if err != nil || len(fields) != 2 || len(fields[0]) != 64 || fields[1] != reservation {
			return
		}
		for _, c := range fields[0] {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return
			}
		}
		_ = exec.CommandContext(cleanup, docker, "--host", "unix://"+socket, "rm", "-f", fields[0]).Run()
	})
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
	stderr, err := os.CreateTemp(dir, "fixture-stderr-")
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	serveDone := make(chan error, 1)
	go func() { serveDone <- gateway.Serve(ctx, &gatewayTestStream{reader: outRead, writer: inWrite}) }()
	type result struct {
		outcome isolatedcontainer.Outcome
		err     error
	}
	runDone := make(chan result, 1)
	var checked atomic.Bool
	go func() {
		outcome, err := isolatedcontainer.RunChecked(ctx, reservation, isolatedcontainer.Config{
			Docker: docker, Socket: socket, ImageID: strings.TrimSpace(string(imageOutput)), Checkout: project,
			Entrypoint: "/bin/sh", Stdin: inRead, Stdout: outWrite, Stderr: stderr,
			Command: []string{"-ec", `mkdir -m 700 /tmp/gateway; export AGENT_COMMANDER_STDIO_GATEWAY_CERT="$1"; exec /workspace/agentctl worker-gateway-stdio /tmp/gateway/api.sock`, "fixture", gateway.Certificate()},
		}, func(_ context.Context, observed isolatedcontainer.PreStart) error {
			if observed.Reservation != reservation || len(observed.ContainerID) != 64 || observed.ImageID != strings.TrimSpace(string(imageOutput)) {
				return errors.New("fixture observed unexpected container identity")
			}
			checked.Store(true)
			return nil
		})
		runDone <- result{outcome, err}
	}()
	ready := false
	for range 100 {
		if exec.CommandContext(ctx, docker, "--host", "unix://"+socket, "exec", name, "test", "-S", "/tmp/gateway/api.sock").Run() == nil {
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		data, _ := os.ReadFile(stderr.Name())
		t.Fatalf("fixture gateway not ready: %s", data)
	}
	if !checked.Load() {
		t.Fatal("fixture pre-start check did not run")
	}
	data, err := exec.CommandContext(ctx, docker, "--host", "unix://"+socket, "inspect", "--format", "{{json .Mounts}}", name).Output()
	if err != nil {
		t.Fatal(err)
	}
	var mounts []struct{ Type, Source, Destination string }
	if err := json.Unmarshal(data, &mounts); err != nil || len(mounts) != 1 || mounts[0].Type != "bind" || mounts[0].Source != project || mounts[0].Destination != "/workspace" {
		t.Fatalf("unexpected fixture mounts: %s (%v)", data, err)
	}
	probe := func(token, method, path string) string {
		t.Helper()
		// The synthetic bearer is sent on stdin, not argv or environment.
		cmd := exec.CommandContext(ctx, docker, "--host", "unix://"+socket, "exec", "-i", name, "sh", "-ec", `IFS= read -r token; printf 'header = "Authorization: Bearer %s"\n' "$token" | curl -K - -s -o /dev/null -w '%{http_code}' --unix-socket /tmp/gateway/api.sock -X "$1" "http://worker$2"`, "fixture", method, path)
		cmd.Stdin = strings.NewReader(token + "\n")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("fixture request: %v: %s", err, out)
		}
		return string(out)
	}
	runPath := "/v1/runs/" + worker.RunID
	if got := probe(worker.Token, "GET", runPath); got != "200" {
		t.Fatalf("authorized fixture request: %s", got)
	}
	if got := probe("synthetic-wrong-token", "GET", runPath); got != "401" {
		t.Fatalf("wrong fixture bearer: %s", got)
	}
	if got := probe(worker.Token, "POST", "/v1/workers/"+worker.ID+"/native-session"); got != "403" {
		t.Fatalf("owner-only native-session route accepted worker bearer: %s", got)
	}
	admitted.Store(false)
	if got := probe(worker.Token, "GET", runPath); got != "403" {
		t.Fatalf("revoked fixture admission: %s", got)
	}
	revoked := errors.New("fixture cancellation")
	cancel(revoked)
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("gateway cancellation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("gateway did not stop")
	}
	select {
	case got := <-runDone:
		if got.outcome != isolatedcontainer.Unknown || !errors.Is(got.err, context.Canceled) || !errors.Is(got.err, revoked) {
			t.Fatalf("container cancellation: %v %v", got.outcome, got.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("container adapter did not stop")
	}
	remaining, err := exec.CommandContext(parent, docker, "--host", "unix://"+socket, "ps", "-a", "--filter", "name=^/"+name+"$", "--format", "{{.Names}}").Output()
	if err != nil || strings.TrimSpace(string(remaining)) != "" {
		t.Fatalf("fixture container cleanup unavailable or incomplete: %q %v", remaining, err)
	}
}
