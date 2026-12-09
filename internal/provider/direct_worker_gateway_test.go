//go:build darwin || linux

package provider

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// This is a synthetic direct-child experiment, not a production launcher or
// an authenticated identity, sandbox, or persistent session. Possession of a
// descriptor can be transferred, stolen by a same-UID peer, or inherited by
// descendants. The production gateway and transport remain unwired here.
type directGatewayTestConfig struct{ Certificate, Token, InvalidToken, Worker, Mode string }

// This fixture invokes the existing gateway transport and admission directly
// with the parent-owned fake upstream. It does not test startWorkerForward or
// its temporary pathname cleanup, nor does it provide an identity boundary.
func directSyntheticGateway(ownerSocket, token string, admission WorkerGatewayAdmission) (*StdioWorkerGateway, error) {
	certificate, public, err := newGatewayCertificate()
	if err != nil {
		return nil, err
	}
	return &StdioWorkerGateway{
		certificate: certificate, publicCert: base64.StdEncoding.EncodeToString(public),
		forward: ownerSocket, closeForward: func() {}, workerToken: token, admission: admission,
	}, nil
}

// Cleanup is nonrecursive and checks the observed path identity. It assumes no
// concurrent same-UID mutation of the test-owned disposable directory; a
// change between the check and removal cannot be excluded.
func directFixturePath(t *testing.T, path string) {
	t.Helper()
	original, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := held.Stat()
	if err != nil || !original.IsDir() || !os.SameFile(original, opened) {
		_ = held.Close()
		t.Fatal("fixture directory changed while opening")
	}
	t.Cleanup(func() {
		current, err := os.Lstat(path)
		if err == nil && current.IsDir() && os.SameFile(original, current) {
			_ = os.Remove(path)
		}
		_ = held.Close()
	})
}

func directFixtureDirectory(t *testing.T, prefix string) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", prefix)
	if err != nil {
		t.Fatal(err)
	}
	directFixturePath(t, dir)
	return dir
}

func directFixtureListener(t *testing.T, dir string) *net.UnixListener {
	t.Helper()
	path := filepath.Join(dir, "owner.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	// Socket descriptor identity is not necessarily the filesystem entry's
	// identity (including on macOS). An lstat comparison detects some changes,
	// but cannot rule out pathname inode reuse or a check/unlink race.
	original, err := os.Lstat(path)
	if err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = listener.Close()
		current, err := os.Lstat(path)
		if err == nil && current.Mode().Type() == original.Mode().Type() && os.SameFile(original, current) {
			_ = os.Remove(path)
		}
	})
	return listener
}

func TestDirectWorkerGatewayChild(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_DIRECT_CHILD") != "1" {
		return
	}
	configFile := os.NewFile(4, "synthetic-config")
	var config directGatewayTestConfig
	if err := json.NewDecoder(configFile).Decode(&config); err != nil {
		t.Fatal(err)
	}
	_ = configFile.Close()
	for _, value := range append(os.Environ(), os.Args...) {
		if strings.Contains(value, config.Token) || strings.Contains(value, config.InvalidToken) {
			t.Fatal("synthetic token leaked through argv or environment")
		}
	}
	unix.CloseOnExec(3)
	file := os.NewFile(3, "direct-gateway")
	stream, err := net.FileConn(file)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if config.Mode == "partial" {
		if _, err := stream.Write([]byte{0x16, 0x03}); err != nil {
			t.Fatal(err)
		}
		fmt.Println("PARTIAL")
		_ = stream.SetReadDeadline(time.Now().Add(5 * time.Second))
		for {
			var data [256]byte
			_, err := stream.Read(data[:])
			if err != nil {
				if timed, ok := err.(net.Error); ok && timed.Timeout() {
					t.Fatal("partial handshake remained open")
				}
				break
			}
		}
		fmt.Println("CLOSED")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	transport, conn, err := connectStdioWorkerGateway(ctx, config.Certificate, stream)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.CloseIdleConnections()
	defer conn.Close()
	// The live socket duplicate must remain close-on-exec; this does not
	// prevent deliberate transfer or access by a privileged same-UID process.
	sys, err := stream.(syscall.Conn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var flags int
	var socketFD int
	var flagErr error
	if err := sys.Control(func(fd uintptr) { socketFD = int(fd); flags, flagErr = unix.FcntlInt(fd, unix.F_GETFD, 0) }); err != nil {
		t.Fatal(err)
	}
	if flagErr != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Fatalf("gateway descriptor is inheritable: %v", flagErr)
	}
	probe := exec.Command("/bin/sh", "-c", fmt.Sprintf("test ! -e /dev/fd/%d", socketFD))
	probe.Env = []string{"PATH=/usr/bin:/bin"}
	if out, err := probe.CombinedOutput(); err != nil {
		t.Fatalf("gateway descriptor survived unrelated exec: %v: %s", err, out)
	}
	fmt.Println("READY")
	client := &http.Client{Transport: transport, Timeout: 4 * time.Second}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "exit" {
			fmt.Println("EXIT")
			return
		}
		token, target := config.Token, config.Worker
		switch line {
		case "self":
		case "invalid-token":
			token = config.InvalidToken
		case "invalid-both":
			token = config.InvalidToken
			if target == "a" {
				target = "b"
			} else {
				target = "a"
			}
		case "other-target":
			if target == "a" {
				target = "b"
			} else {
				target = "a"
			}
		case "after-close":
		default:
			t.Fatalf("invalid command %q", line)
		}
		req, err := http.NewRequest(http.MethodGet, "https://worker-gateway/worker/"+target, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		response, err := client.Do(req)
		if err != nil {
			fmt.Println("ERROR")
			continue
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			fmt.Println("ERROR")
			continue
		}
		fmt.Printf("%d %s\n", response.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
}

type directGatewayTestChild struct {
	cmd     *exec.Cmd
	input   io.WriteCloser
	output  *bufio.Scanner
	done    chan error
	cancel  context.CancelFunc
	gateway *StdioWorkerGateway
}

func (c *directGatewayTestChild) line(t *testing.T) string {
	t.Helper()
	result := make(chan string, 1)
	go func() {
		if c.output.Scan() {
			result <- c.output.Text()
		} else {
			result <- "<closed>"
		}
	}()
	select {
	case line := <-result:
		return line
	case <-time.After(8 * time.Second):
		t.Fatal("direct child timed out")
		return ""
	}
}
func (c *directGatewayTestChild) command(t *testing.T, value string) string {
	t.Helper()
	if _, err := fmt.Fprintln(c.input, value); err != nil {
		t.Fatal(err)
	}
	return c.line(t)
}

func startDirectGatewayTestChild(t *testing.T, ownerSocket, checkout, worker, token, invalid, mode string, active *atomic.Bool) *directGatewayTestChild {
	t.Helper()
	gate, err := directSyntheticGateway(ownerSocket, token, gatewayAdmissionFunc(func(ctx context.Context, request WorkerGatewayRequest) error {
		if !active.Load() || request.RequestURI != "/worker/"+worker {
			return errors.New("synthetic denial")
		}
		return ctx.Err()
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		gate.Close()
		t.Fatal(err)
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	hostFile, childFile := os.NewFile(uintptr(fds[0]), "host-channel"), os.NewFile(uintptr(fds[1]), "child-channel")
	host, err := net.FileConn(hostFile)
	_ = hostFile.Close()
	if err != nil {
		_ = childFile.Close()
		gate.Close()
		t.Fatal(err)
	}
	configRead, configWrite, err := os.Pipe()
	if err != nil {
		_ = childFile.Close()
		_ = host.Close()
		gate.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = childFile.Close(); _ = host.Close(); _ = configRead.Close(); _ = configWrite.Close() })
	cmd := exec.Command(os.Args[0], "-test.run=^TestDirectWorkerGatewayChild$")
	cmd.Dir = checkout
	cmd.Env = []string{"PATH=/usr/bin:/bin", "COMMANDER_TEST_DIRECT_CHILD=1"}
	cmd.ExtraFiles = []*os.File{childFile, configRead}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = childFile.Close()
	_ = configRead.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- gate.Serve(ctx, host) }()
	child := &directGatewayTestChild{cmd: cmd, input: input, output: bufio.NewScanner(output), done: done, cancel: cancel, gateway: gate}
	t.Cleanup(func() { cancel(); gate.Close(); _ = input.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	config := directGatewayTestConfig{Certificate: gate.Certificate(), Token: token, InvalidToken: invalid, Worker: worker, Mode: mode}
	if err := json.NewEncoder(configWrite).Encode(config); err != nil {
		_ = configWrite.Close()
		t.Fatal(err)
	}
	if err := configWrite.Close(); err != nil {
		t.Fatal(err)
	}
	return child
}

func TestDirectWorkerGatewaySyntheticProcessBinding(t *testing.T) {
	dir := directFixtureDirectory(t, "ac-direct-gateway-")
	checkout := filepath.Join(dir, "checkout")
	if err := os.Mkdir(checkout, 0700); err != nil {
		t.Fatal(err)
	}
	directFixturePath(t, checkout)
	listener := directFixtureListener(t, dir)
	makeToken := func() string {
		t.Helper()
		var b [32]byte
		if _, err := rand.Read(b[:]); err != nil {
			t.Fatal(err)
		}
		return hex.EncodeToString(b[:])
	}
	tokenA, tokenB, invalid := makeToken(), makeToken(), makeToken()
	if tokenA == tokenB || tokenA == invalid || tokenB == invalid {
		t.Fatal("synthetic token collision")
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer " + tokenA:
			_, _ = w.Write([]byte("worker-a"))
		case "Bearer " + tokenB:
			_, _ = w.Write([]byte("worker-b"))
		default:
			http.Error(w, "denied", http.StatusUnauthorized)
		}
	}), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	var activeA, activeB atomic.Bool
	activeA.Store(true)
	activeB.Store(true)
	a := startDirectGatewayTestChild(t, listener.Addr().String(), checkout, "a", tokenA, invalid, "normal", &activeA)
	b := startDirectGatewayTestChild(t, listener.Addr().String(), checkout, "b", tokenB, invalid, "normal", &activeB)
	if got := a.line(t); got != "READY" {
		t.Fatalf("child a: %s", got)
	}
	if got := b.line(t); got != "READY" {
		t.Fatalf("child b: %s", got)
	}
	for _, tc := range []struct {
		child         *directGatewayTestChild
		command, want string
	}{
		{a, "self", "200 worker-a"}, {b, "self", "200 worker-b"},
		{a, "invalid-token", "401 worker credential required"}, {b, "invalid-token", "401 worker credential required"},
		{a, "invalid-both", "401 worker credential required"}, {b, "invalid-both", "401 worker credential required"},
		{a, "other-target", "403 worker request not authorized"}, {b, "other-target", "403 worker request not authorized"},
	} {
		if got := tc.child.command(t, tc.command); got != tc.want {
			t.Fatalf("%s got %q, want %q", tc.command, got, tc.want)
		}
	}
	activeA.Store(false)
	if got := a.command(t, "self"); got != "403 worker request not authorized" {
		t.Fatalf("revoked a: %q", got)
	}
	if got := b.command(t, "self"); got != "200 worker-b" {
		t.Fatalf("b affected by a revocation: %q", got)
	}
	a.gateway.Close()
	if got := a.command(t, "after-close"); got != "ERROR" {
		t.Fatalf("closed channel reused: %q", got)
	}
	select {
	case <-a.done:
	case <-time.After(5 * time.Second):
		t.Fatal("closed gateway did not exit")
	}
	entries, err := os.ReadDir(checkout)
	if err != nil || len(entries) != 0 {
		t.Fatalf("checkout received bootstrap files: %v %v", entries, err)
	}
}

func TestDirectWorkerGatewayPartialHandshakeAndRestart(t *testing.T) {
	dir := directFixtureDirectory(t, "ac-direct-restart-")
	listener := directFixtureListener(t, dir)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("synthetic")) })}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	var active atomic.Bool
	active.Store(true)
	child := startDirectGatewayTestChild(t, listener.Addr().String(), dir, "a", "fixture-token-a", "fixture-token-b", "partial", &active)
	if got := child.line(t); got != "PARTIAL" {
		t.Fatalf("partial child: %s", got)
	}
	child.cancel()
	select {
	case <-child.done:
	case <-time.After(5 * time.Second):
		t.Fatal("canceled handshake did not stop")
	}
	if got := child.line(t); got != "CLOSED" {
		t.Fatalf("partial channel survived cancellation: %s", got)
	}
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	if err := child.gateway.Serve(context.Background(), left); err == nil {
		t.Fatal("closed gateway accepted a replacement stream")
	}
	// A restarted service must allocate a fresh channel; the old endpoint is
	// closed and this test does not infer identity from a PID or session name.
}

// This subprocess models a gateway host dying; it intentionally uses only a
// synthetic token and admission. It does not authenticate the runner, secure
// the Docker daemon, or establish a worker OS boundary.
func TestDirectGatewayHostSubprocess(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_DIRECT_HOST") != "1" {
		return
	}
	file := os.NewFile(3, "synthetic-host-channel")
	stream, err := net.FileConn(file)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	gate, err := directSyntheticGateway(os.Getenv("COMMANDER_TEST_OWNER_SOCKET"), "fixture-token-a", gatewayAdmissionFunc(func(ctx context.Context, request WorkerGatewayRequest) error {
		if request.RequestURI != "/worker/a" {
			return errors.New("synthetic denial")
		}
		return ctx.Err()
	}))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println(gate.Certificate())
	if err := gate.Serve(context.Background(), stream); err != nil {
		t.Fatal(err)
	}
}

func TestDirectWorkerGatewayHostRestartClosesOldChannel(t *testing.T) {
	dir := directFixtureDirectory(t, "ac-direct-host-restart-")
	listener := directFixtureListener(t, dir)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-token-a" {
			http.Error(w, "denied", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("fixture-ok"))
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	type liveHost struct {
		cmd       *exec.Cmd
		stream    net.Conn
		transport *http.Transport
		client    *http.Client
	}
	start := func() *liveHost {
		t.Helper()
		fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		unix.CloseOnExec(fds[0])
		unix.CloseOnExec(fds[1])
		ownerFile, childFile := os.NewFile(uintptr(fds[0]), "test-runner"), os.NewFile(uintptr(fds[1]), "test-host")
		stream, err := net.FileConn(ownerFile)
		_ = ownerFile.Close()
		if err != nil {
			_ = childFile.Close()
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestDirectGatewayHostSubprocess$")
		cmd.Dir = dir
		cmd.Env = []string{"PATH=/usr/bin:/bin", "COMMANDER_TEST_DIRECT_HOST=1", "COMMANDER_TEST_OWNER_SOCKET=" + listener.Addr().String()}
		cmd.ExtraFiles = []*os.File{childFile}
		output, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		_ = childFile.Close()
		t.Cleanup(func() { _ = stream.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
		line := make(chan string, 1)
		go func() { value, _ := bufio.NewReader(output).ReadString('\n'); line <- strings.TrimSpace(value) }()
		var registration string
		select {
		case registration = <-line:
		case <-time.After(5 * time.Second):
			t.Fatal("gateway host did not start")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		transport, _, err := connectStdioWorkerGateway(ctx, registration, stream)
		if err != nil {
			t.Fatal(err)
		}
		return &liveHost{cmd: cmd, stream: stream, transport: transport, client: &http.Client{Transport: transport, Timeout: 3 * time.Second}}
	}
	request := func(client *http.Client) (int, error) {
		req, _ := http.NewRequest(http.MethodGet, "https://worker-gateway/worker/a", nil)
		req.Header.Set("Authorization", "Bearer fixture-token-a")
		response, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		defer response.Body.Close()
		_, err = io.Copy(io.Discard, response.Body)
		return response.StatusCode, err
	}
	first := start()
	if code, err := request(first.client); err != nil || code != http.StatusOK {
		t.Fatalf("first host: %d %v", code, err)
	}
	if err := first.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = first.cmd.Wait()
	if code, err := request(first.client); err == nil {
		t.Fatalf("old channel survived host death: %d", code)
	}
	second := start()
	if code, err := request(first.client); err == nil {
		t.Fatalf("old channel rebound to new host: %d", code)
	}
	if code, err := request(second.client); err != nil || code != http.StatusOK {
		t.Fatalf("fresh host channel: %d %v", code, err)
	}
	first.transport.CloseIdleConnections()
	second.transport.CloseIdleConnections()
}

func TestDirectGatewayFixturePreservesRegularFileReplacement(t *testing.T) {
	var dir, socket string
	var directoryInfo, replacementInfo os.FileInfo
	t.Cleanup(func() {
		if current, err := os.Lstat(socket); err == nil && replacementInfo != nil && os.SameFile(current, replacementInfo) {
			_ = os.Remove(socket)
		}
		if current, err := os.Lstat(dir); err == nil && directoryInfo != nil && os.SameFile(current, directoryInfo) {
			_ = os.Remove(dir)
		}
	})
	t.Run("replacement", func(t *testing.T) {
		dir = directFixtureDirectory(t, "ac-direct-replaced-")
		var err error
		directoryInfo, err = os.Lstat(dir)
		if err != nil {
			t.Fatal(err)
		}
		listener := directFixtureListener(t, dir)
		socket = filepath.Join(dir, "owner.sock")
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(socket); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(socket, []byte("synthetic replacement"), 0600); err != nil {
			t.Fatal(err)
		}
		replacementInfo, err = os.Lstat(socket)
		if err != nil {
			t.Fatal(err)
		}
	})
	data, err := os.ReadFile(socket)
	if err != nil || string(data) != "synthetic replacement" {
		t.Fatalf("fixture cleanup removed replacement: %q %v", data, err)
	}
}
