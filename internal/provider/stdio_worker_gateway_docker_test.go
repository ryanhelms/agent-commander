package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

	"agentcommander/internal/service"
)

type gatewayTestStream struct {
	reader io.ReadCloser
	writer io.WriteCloser
}

func (s *gatewayTestStream) Read(p []byte) (int, error)  { return s.reader.Read(p) }
func (s *gatewayTestStream) Write(p []byte) (int, error) { return s.writer.Write(p) }
func (s *gatewayTestStream) Close() error                { _ = s.writer.Close(); return s.reader.Close() }
func (s *gatewayTestStream) SetReadDeadline(t time.Time) error {
	return s.reader.(*os.File).SetReadDeadline(t)
}
func (s *gatewayTestStream) SetWriteDeadline(t time.Time) error {
	return s.writer.(*os.File).SetWriteDeadline(t)
}

// This opt-in test uses the installed Docker daemon and a cached image. The
// container is an explicit fixture, not a supported production worker backend.
func TestStdioWorkerGatewayInDocker(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_DOCKER_GATEWAY") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_DOCKER_GATEWAY=1 to exercise Docker isolation")
	}
	dir, err := os.MkdirTemp("/tmp", "ac-gateway-docker-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(dir, "project")
	if err := os.Mkdir(project, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "allowed.txt"), []byte("allowed"), 0644); err != nil {
		t.Fatal(err)
	}
	unselected := filepath.Join(dir, "unselected")
	if err := os.Mkdir(unselected, 0755); err != nil {
		t.Fatal(err)
	}
	unselectedFile := filepath.Join(unselected, "unselected.txt")
	if err := os.WriteFile(unselectedFile, []byte("unselected"), 0644); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/isolated_fixture_acp.py")
	if err != nil {
		t.Fatal(err)
	}
	fixturePath := filepath.Join(dir, "fixture.py")
	if err := os.WriteFile(fixturePath, fixture, 0644); err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(dir, "private")
	if err := os.Mkdir(private, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(private, "secret"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(private, "secret"), filepath.Join(project, "escape")); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "agentctl")
	build := exec.Command("go", "build", "-o", binary, "../../cmd/agentctl")
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build container agentctl: %v\n%s", err, output)
	}
	if err := os.Chmod(binary, 0755); err != nil {
		t.Fatal(err)
	}
	withoutNoNewPrivileges := exec.Command("docker", "run", "--rm", "-i", "--network", "none", "--cap-drop", "ALL", "--read-only", "--user", "65534:65534",
		"--tmpfs", "/tmp:rw,nosuid,nodev,noexec,mode=1777", "--mount", "type=bind,src="+binary+",dst=/agentctl,readonly",
		"golang:1.26-bookworm", "sh", "-c", "mkdir -m 700 /tmp/gateway && exec /agentctl worker-gateway-stdio /tmp/gateway/api.sock")
	withoutOutput, withoutErr := withoutNoNewPrivileges.CombinedOutput()
	if withoutErr == nil || !bytes.Contains(withoutOutput, []byte("requires no-new-privileges")) {
		t.Fatalf("gateway without no-new-privileges returned %v: %s", withoutErr, withoutOutput)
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
	var runReads atomic.Int32
	ownerServer := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/runs/") && !strings.Contains(strings.TrimPrefix(r.URL.Path, "/v1/runs/"), "/") {
			runReads.Add(1)
		}
		handler.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = ownerServer.Serve(listener) }()
	t.Cleanup(func() { _ = ownerServer.Close() })
	owner := forwardSocketClient(ownerSocket)
	body, _ := json.Marshal(map[string]string{"path": project, "task": "Exercise isolated gateway"})
	response, err := owner.Post("http://commander/v1/runs", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("create run: %d", response.StatusCode)
	}
	var worker service.LaunchSpec
	select {
	case worker = <-launcher.started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker not launched")
	}
	var admitted atomic.Bool
	admitted.Store(true)
	gateway, err := NewAuthorizedStdioWorkerGateway(ownerSocket, worker.Token, gatewayAdmissionFunc(func(ctx context.Context, _ WorkerGatewayRequest) error {
		if !admitted.Load() {
			return errors.New("fixture authority revoked")
		}
		return ctx.Err()
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer gateway.Close()
	name := "ac-gateway-test-" + filepath.Base(dir)[len("ac-gateway-docker-"):]
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	gatewayCtx, cancelGateway := context.WithCancel(ctx)
	defer cancelGateway()
	cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "-i", "--name", name,
		"--network", "none", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--read-only", "--user", "65534:65534",
		"--tmpfs", "/tmp:rw,nosuid,nodev,noexec,mode=1777",
		"--mount", "type=bind,src="+binary+",dst=/agentctl,readonly",
		"--mount", "type=bind,src="+project+",dst=/workspace,readonly",
		"--mount", "type=bind,src="+fixturePath+",dst=/fixture.py,readonly",
		"--env", StdioWorkerGatewayCertificate+"="+gateway.Certificate(),
		"golang:1.26-bookworm", "sh", "-c", "mkdir -m 700 /tmp/gateway && exec /agentctl worker-gateway-stdio /tmp/gateway/api.sock")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	processDone := make(chan error, 1)
	go func() { processDone <- cmd.Wait() }()
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run(); _ = cmd.Process.Kill() })
	serveDone := make(chan error, 1)
	go func() { serveDone <- gateway.Serve(gatewayCtx, &gatewayTestStream{reader: output, writer: input}) }()
	ready := false
	for range 100 {
		probe := exec.CommandContext(ctx, "docker", "exec", name, "test", "-S", "/tmp/gateway/api.sock")
		if probe.Run() == nil {
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatal("container gateway did not become ready")
	}
	beforeFixture := runReads.Load()
	runIsolatedACPFixture(t, ctx, name, project, worker, ownerSocket, filepath.Join(private, "state.json"), unselectedFile)
	if runReads.Load() <= beforeFixture {
		t.Fatal("fixture did not read its Commander run through the service")
	}
	fixtureStopped := false
	for range 30 {
		check := exec.CommandContext(ctx, "docker", "exec", name, "sh", "-c", "test -f /tmp/gateway/fixture.pid && ! kill -0 $(cat /tmp/gateway/fixture.pid) 2>/dev/null")
		if check.Run() == nil {
			fixtureStopped = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !fixtureStopped {
		t.Fatal("ACP fixture process did not exit after its runtime closed")
	}
	probe := func(script string) string {
		t.Helper()
		command := exec.CommandContext(ctx, "docker", "exec", "--env", "WORKER_TOKEN="+worker.Token, "--env", "WORKER_ID="+worker.ID, "--env", "RUN_ID="+worker.RunID, "--env", "OWNER_PATH="+ownerSocket, "--env", "STATE_PATH="+filepath.Join(private, "state.json"), name, "sh", "-c", script)
		out, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("container probe: %v\n%s", err, out)
		}
		return string(out)
	}
	probe(`set -eu
mkdir -m 755 /tmp/public-gateway
ln -s /tmp/gateway /tmp/gateway-link
if /agentctl worker-gateway-stdio /tmp/public-gateway/socket </dev/null >/dev/null 2>&1; then exit 1; fi
if /agentctl worker-gateway-stdio /tmp/gateway-link/socket </dev/null >/dev/null 2>&1; then exit 2; fi
if /agentctl worker-gateway-stdio /tmp/gateway/api.sock </dev/null >/dev/null 2>&1; then exit 3; fi
mkdir -m 700 /tmp/gateway-acl
if python3 -c 'import errno,os,struct
e=lambda tag,perm,uid=0xffffffff: struct.pack("<HHI",tag,perm,uid)
acl=struct.pack("<I",2)+e(1,7)+e(2,7,65533)+e(4,0)+e(16,7)+e(32,0)
try:
    os.setxattr("/tmp/gateway-acl","system.posix_acl_access",acl)
except OSError as error:
    if error.errno == errno.ENOTSUP: raise SystemExit(77)
    raise'; then
  if /agentctl worker-gateway-stdio /tmp/gateway-acl/socket </dev/null >/dev/null 2>&1; then exit 4; fi
  chmod 700 /tmp/gateway-acl
else
  status=$?
  [ "$status" = 77 ] || exit "$status"
fi`)
	otherUser := exec.CommandContext(ctx, "docker", "exec", "--user", "65533:65533", name, "test", "-x", "/tmp/gateway-acl")
	if err := otherUser.Run(); err == nil {
		t.Fatal("masked ACL granted another UID access")
	}
	root := exec.CommandContext(ctx, "docker", "exec", "--user", "0:0", name, "/agentctl", "worker-gateway-stdio", "/tmp/gateway/root.sock")
	if err := root.Run(); err == nil {
		t.Fatal("gateway accepted a root guest")
	}
	out := probe(`set -eu
[ "$(cat /workspace/allowed.txt)" = allowed ]
[ ! -e /workspace/escape ]
[ ! -e "$OWNER_PATH" ]
[ ! -e "$STATE_PATH" ]
if (echo denied > /workspace/new-file) 2>/dev/null; then exit 2; fi
python3 -c 'import socket
s=socket.socket()
s.settimeout(1)
try:
    s.connect(("1.1.1.1",53))
except OSError:
    pass
else:
    raise SystemExit("network was reachable")'
for i in 1 2 3 4 5 6 7 8; do curl -s -o /dev/null -w '%{http_code}\n' --unix-socket /tmp/gateway/api.sock -H "Authorization: Bearer $WORKER_TOKEN" "http://worker/v1/runs/$RUN_ID" & done
wait
curl -s -o /dev/null -w '%{http_code}\n' --unix-socket /tmp/gateway/api.sock http://worker/v1/projects
curl -s -o /dev/null -w '%{http_code}\n' --unix-socket /tmp/gateway/api.sock -H "Authorization: Bearer $WORKER_TOKEN" http://worker/v1/projects
curl -s -o /dev/null -w '%{http_code}\n' --unix-socket /tmp/gateway/api.sock -H 'Authorization: Bearer wrong-token' http://worker/v1/projects`)
	lines := strings.Fields(out)
	if len(lines) != 11 {
		t.Fatalf("unexpected probe output %q", out)
	}
	for _, line := range lines[:8] {
		if line != "200" {
			t.Fatalf("concurrent worker call returned %s in %q", line, out)
		}
	}
	if fmt.Sprint(lines[8:]) != "[401 403 401]" {
		t.Fatalf("unexpected authorization results %q", out)
	}
	duplicateCredentials := probe(`set -eu
curl -s -o /dev/null -w '%{http_code}\n' --unix-socket /tmp/gateway/api.sock -H "Authorization: Bearer $WORKER_TOKEN" -H 'authorization: Bearer wrong-token' "http://worker/v1/runs/$RUN_ID"
curl -s -o /dev/null -w '%{http_code}\n' --unix-socket /tmp/gateway/api.sock -H "Authorization: Bearer $WORKER_TOKEN" -H "Authorization: Bearer $WORKER_TOKEN" "http://worker/v1/runs/$RUN_ID"`)
	if got := strings.Fields(duplicateCredentials); fmt.Sprint(got) != "[401 401]" {
		t.Fatalf("guest ambiguous-credential attempts returned %q", duplicateCredentials)
	}
	// ACP session registration is performed by the trusted host runner, not
	// the isolated adapter. A guest must not reach this owner-only operation,
	// even when it presents its own valid worker credential.
	bindAttempts := probe(`set -eu
for authorization in missing worker; do
  if [ "$authorization" = worker ]; then
    curl -s -o /dev/null -w '%{http_code}\n' --unix-socket /tmp/gateway/api.sock -X POST -H "Authorization: Bearer $WORKER_TOKEN" -H 'Content-Type: application/json' -d '{}' "http://worker/v1/workers/$WORKER_ID/native-session"
  else
    curl -s -o /dev/null -w '%{http_code}\n' --unix-socket /tmp/gateway/api.sock -X POST -H 'Content-Type: application/json' -d '{}' "http://worker/v1/workers/$WORKER_ID/native-session"
  fi
done`)
	if got := strings.Fields(bindAttempts); fmt.Sprint(got) != "[401 403]" {
		t.Fatalf("guest native-session binding attempts returned %q", bindAttempts)
	}
	toolsRoute := `curl -s -o /dev/null -w '%{http_code}' --unix-socket /tmp/gateway/api.sock -H "Authorization: Bearer $WORKER_TOKEN" "http://worker/v1/runs/$RUN_ID/workers/$WORKER_ID/tools"`
	if got := probe(toolsRoute); got != "200" {
		t.Fatalf("running coordinator tools: %q", got)
	}
	admitted.Store(false)
	if got := probe(toolsRoute); got != "403" {
		t.Fatalf("gateway forwarded a revoked worker: %q", got)
	}
	admitted.Store(true)
	response, err = owner.Post("http://commander/v1/runs/"+worker.RunID+"/stop", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("stop run: %d", response.StatusCode)
	}
	if got := probe(toolsRoute); got != "403" {
		t.Fatalf("stopped coordinator tools: %q", got)
	}
	cancelGateway()
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("gateway shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("gateway did not stop")
	}
	select {
	case <-processDone:
	case <-time.After(5 * time.Second):
		t.Fatal("container bridge did not exit when host transport closed")
	}
}
