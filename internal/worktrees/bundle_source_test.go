package worktrees

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testPipeBundle struct {
	pipe    *os.File
	started chan struct{}
	once    sync.Once
}

func (b *testPipeBundle) ReadContext(ctx context.Context, p []byte) (int, error) {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { _ = b.pipe.Close(); close(done) })
	b.once.Do(func() { close(b.started) })
	n, err := b.pipe.Read(p)
	if !stop() {
		<-done
	}
	if ctx.Err() != nil {
		return n, ctx.Err()
	}
	return n, err
}

type testBundleFunc func(context.Context, []byte) (int, error)

func (f testBundleFunc) ReadContext(ctx context.Context, p []byte) (int, error) {
	return f(ctx, p)
}

type testDeadlineErrorsConn struct {
	net.Conn
	readStarted, readRelease, interrupted chan struct{}
	readErr, interruptErr, resetErr       error
	deadlineCalls                         atomic.Int32
}

func (c *testDeadlineErrorsConn) Read([]byte) (int, error) {
	close(c.readStarted)
	<-c.readRelease
	return 0, c.readErr
}

func (c *testDeadlineErrorsConn) SetReadDeadline(deadline time.Time) error {
	if deadline.IsZero() {
		return c.resetErr
	}
	if c.deadlineCalls.Add(1) == 1 {
		return c.Conn.SetReadDeadline(deadline)
	}
	close(c.interrupted)
	return c.interruptErr
}

type closeRaceSource struct {
	source   BundleSource
	started  chan struct{}
	finished chan error
	release  chan struct{}
}

func (s *closeRaceSource) ReadContext(ctx context.Context, p []byte) (int, error) {
	close(s.started)
	n, err := s.source.ReadContext(ctx, p)
	s.finished <- err
	select {
	case <-s.release:
	case <-ctx.Done():
	}
	return n, err
}

func returnFixture(t *testing.T) (Checkout, Checkout, string, []byte) {
	t.Helper()
	ctx := context.Background()
	_, target := makeRepository(t)
	worker, err := PrepareStandalone(ctx, target, filepath.Join(t.TempDir(), "worker"), "worker-one")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"config", "user.name", "Worker"}, {"config", "user.email", "worker@example.test"}, {"commit", "--allow-empty", "-m", "worker commit"}} {
		if _, err := git(ctx, worker.Path, args...); err != nil {
			t.Fatal(err)
		}
	}
	data, revision := standaloneBundle(t, worker)
	return target, worker, revision, data
}

func assertReceiptClean(t *testing.T, scratch string, target Checkout, revision string) {
	t.Helper()
	entries, err := os.ReadDir(scratch)
	if err != nil || len(entries) != 0 {
		t.Fatalf("receipt scratch not cleaned: %v, %v", entries, err)
	}
	if _, err := git(context.Background(), target.Path, "cat-file", "-e", revision); err == nil {
		t.Fatal("rejected receipt imported a worker commit")
	}
}

func TestReceiveStandalonePipeCancellation(t *testing.T) {
	target, worker, revision, _ := returnFixture(t)
	scratch := t.TempDir()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	source := &testPipeBundle{pipe: reader, started: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- ReceiveStandalone(ctx, target, worker, revision, scratch, source) }()
	select {
	case <-source.started:
	case <-time.After(10 * time.Second):
		t.Fatal("bundle source was not read")
	}
	select {
	case err := <-done:
		t.Fatalf("receipt unexpectedly returned before cancellation: %v", err)
	default:
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want cancellation", err)
		}
	case <-time.After(3 * time.Second):
		_ = reader.Close()
		<-done
		t.Fatal("cancellation did not unblock the pipe")
	}
	assertReceiptClean(t, scratch, target, revision)
}

func TestReceiveStandaloneSourceFailureAndCancellationRace(t *testing.T) {
	target, worker, revision, _ := returnFixture(t)
	want := errors.New("injected source failure")
	for _, mode := range []string{"partial-error", "cancel-with-eof", "no-progress", "invalid-count"} {
		t.Run(mode, func(t *testing.T) {
			scratch := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			source := testBundleFunc(func(_ context.Context, p []byte) (int, error) {
				switch mode {
				case "partial-error":
					copy(p, "partial")
					return len("partial"), want
				case "cancel-with-eof":
					cancel()
					return 0, io.EOF
				case "no-progress":
					return 0, nil
				default:
					return len(p) + 1, nil
				}
			})
			err := ReceiveStandalone(ctx, target, worker, revision, scratch, source)
			switch mode {
			case "partial-error":
				if !errors.Is(err, want) {
					t.Fatalf("got %v, want source error", err)
				}
			case "cancel-with-eof":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("got %v, want cancellation", err)
				}
			case "no-progress":
				if !errors.Is(err, io.ErrNoProgress) {
					t.Fatalf("got %v, want no progress", err)
				}
			default:
				if err == nil {
					t.Fatal("invalid byte count accepted")
				}
			}
			assertReceiptClean(t, scratch, target, revision)
		})
	}
}

func TestReceiveStandaloneRequiresDeadlineAndSource(t *testing.T) {
	target, worker, revision, data := returnFixture(t)
	scratch := t.TempDir()
	if err := ReceiveStandalone(context.Background(), target, worker, revision, scratch, testMemoryBundle{bytes.NewReader(data)}); err == nil {
		t.Fatal("missing deadline accepted")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var missing *testPipeBundle
	if err := ReceiveStandalone(ctx, target, worker, revision, scratch, missing); err == nil {
		t.Fatal("typed nil source accepted")
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if err := ReceiveStandalone(canceled, target, worker, revision, scratch, testMemoryBundle{bytes.NewReader(data)}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation", err)
	}
	assertReceiptClean(t, scratch, target, revision)
}

func tcpPair(t *testing.T) (*net.TCPConn, *net.TCPConn) {
	t.Helper()
	l, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	client, err := net.DialTCP("tcp", nil, l.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	server, err := l.AcceptTCP()
	if err != nil {
		client.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	return client, server
}

func TestStreamBundleSourceCancellationAndReuse(t *testing.T) {
	client, server := tcpPair(t)
	source, err := NewStreamBundleSource(client)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	started, done := make(chan struct{}), make(chan error, 1)
	go func() {
		close(started)
		_, err := source.ReadContext(ctx, make([]byte, 4))
		done <- err
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want cancellation", err)
		}
	case <-time.After(3 * time.Second):
		_ = client.Close()
		<-done
		t.Fatal("stream cancellation did not unblock")
	}
	if _, err := server.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	next, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	buf := make([]byte, 2)
	n, err := source.ReadContext(next, buf)
	if err != nil || n != 2 || string(buf) != "ok" {
		t.Fatalf("stream did not recover after cancellation: %q, %v", buf[:n], err)
	}
}

func TestStreamBundleSourceDeadlineAndConcurrentRead(t *testing.T) {
	client, _ := tcpPair(t)
	source, err := NewStreamBundleSource(client)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	done := make(chan error, 1)
	go func() {
		_, err := source.ReadContext(ctx, make([]byte, 1))
		done <- err
	}()
	stream := source.(*streamBundleSource)
	deadline := time.Now().Add(3 * time.Second)
	for !stream.active.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !stream.active.Load() {
		cancel()
		<-done
		t.Fatal("first read did not begin")
	}
	if _, err := source.ReadContext(ctx, make([]byte, 1)); err == nil {
		cancel()
		<-done
		t.Fatal("concurrent read accepted")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation", err)
	}

	short, stop := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer stop()
	if _, err := source.ReadContext(short, make([]byte, 1)); err == nil {
		t.Fatal("deadline did not interrupt the blocked stream")
	}
}

func TestStreamBundleSourcePreservesErrorsOnCancellation(t *testing.T) {
	client, _ := tcpPair(t)
	source, err := NewStreamBundleSource(client)
	if err != nil {
		t.Fatal(err)
	}
	readErr := errors.New("synthetic transport failure")
	interruptErr := errors.New("synthetic interrupt deadline failure")
	resetErr := errors.New("synthetic deadline reset failure")
	conn := &testDeadlineErrorsConn{
		Conn: client, readStarted: make(chan struct{}), readRelease: make(chan struct{}), interrupted: make(chan struct{}),
		readErr: readErr, interruptErr: interruptErr, resetErr: resetErr,
	}
	source.(*streamBundleSource).conn = conn
	base, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	ctx, cancel := context.WithCancelCause(base)
	defer cancel(nil)
	revoked := errors.New("synthetic revocation")
	done := make(chan error, 1)
	go func() {
		_, err := source.ReadContext(ctx, make([]byte, 1))
		done <- err
	}()
	defer func() {
		select {
		case <-conn.readRelease:
		default:
			close(conn.readRelease)
		}
	}()
	select {
	case <-conn.readStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("stream read did not start")
	}
	cancel(revoked)
	select {
	case <-conn.interrupted:
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation deadline callback did not run")
	}
	close(conn.readRelease)
	select {
	case err := <-done:
		for _, want := range []error{context.Canceled, revoked, readErr, interruptErr, resetErr} {
			if !errors.Is(err, want) {
				t.Fatalf("got %v, missing %v", err, want)
			}
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream read did not return")
	}
}

func TestReceiveStandaloneFromStream(t *testing.T) {
	target, worker, revision, data := returnFixture(t)
	client, server := tcpPair(t)
	source, err := NewStreamBundleSource(client)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := io.Copy(server, bytes.NewReader(data))
		if err == nil {
			err = server.CloseWrite()
		}
		result <- err
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := ReceiveStandalone(ctx, target, worker, revision, t.TempDir(), source); err != nil {
		t.Fatalf("receive real stream: %v", err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if _, err := git(context.Background(), target.Path, "cat-file", "-e", revision); err != nil {
		t.Fatalf("valid worker revision not imported: %v", err)
	}
}

func TestReceiveStandaloneStreamEOFAndCancellation(t *testing.T) {
	target, worker, revision, data := returnFixture(t)
	client, server := tcpPair(t)
	source, err := NewStreamBundleSource(client)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	wrap := testBundleFunc(func(ctx context.Context, p []byte) (int, error) {
		n, err := source.ReadContext(ctx, p)
		if err == io.EOF {
			cancel()
		}
		return n, err
	})
	written := make(chan error, 1)
	go func() {
		_, err := io.Copy(server, bytes.NewReader(data))
		if err == nil {
			err = server.CloseWrite()
		}
		written <- err
	}()
	scratch := t.TempDir()
	err = ReceiveStandalone(ctx, target, worker, revision, scratch, wrap)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation at stream EOF", err)
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	assertReceiptClean(t, scratch, target, revision)
}

func TestReceiveStandaloneClosedStreamAndCancellation(t *testing.T) {
	target, worker, revision, _ := returnFixture(t)
	client, _ := tcpPair(t)
	source, err := NewStreamBundleSource(client)
	if err != nil {
		t.Fatal(err)
	}
	wrapped := &closeRaceSource{source: source, started: make(chan struct{}), finished: make(chan error, 1), release: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	scratch, done := t.TempDir(), make(chan error, 1)
	go func() { done <- ReceiveStandalone(ctx, target, worker, revision, scratch, wrapped) }()
	select {
	case <-wrapped.started:
	case <-time.After(10 * time.Second):
		t.Fatal("stream source was not read")
	}
	_ = client.Close()
	select {
	case err := <-wrapped.finished:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("got %v, want closed stream/deadline error", err)
		}
	case <-time.After(3 * time.Second):
		cancel()
		<-done
		t.Fatal("closing the real stream did not unblock")
	}
	cancel()
	close(wrapped.release)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !errors.Is(err, net.ErrClosed) {
			t.Fatalf("got %v, want both cancellation and closed stream", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("receipt did not return")
	}
	assertReceiptClean(t, scratch, target, revision)
}

func TestStreamBundleSourceRejectsUnsupported(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	if _, err := NewStreamBundleSource(left); err == nil {
		t.Fatal("unsupported connection type accepted")
	}
	client, _ := tcpPair(t)
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStreamBundleSource(client); err == nil {
		t.Fatal("closed stream with unavailable deadlines accepted")
	}
	client, _ = tcpPair(t)
	source, err := NewStreamBundleSource(client)
	if err != nil {
		t.Fatal(err)
	}
	_ = client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := source.ReadContext(ctx, make([]byte, 1)); err == nil {
		t.Fatal("failed deadline setup accepted")
	}
}

func TestUnixStreamBundleSource(t *testing.T) {
	// Keep the Unix socket path within macOS's limit.
	dir, err := os.MkdirTemp("/tmp", "ac-bundle-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	addr := &net.UnixAddr{Name: filepath.Join(dir, "stream"), Net: "unix"}
	listener, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	source, err := NewStreamBundleSource(client)
	if err != nil {
		t.Fatal(err)
	}
	readCtx, stopRead := context.WithTimeout(context.Background(), 30*time.Second)
	started, done := make(chan struct{}), make(chan error, 1)
	go func() {
		close(started)
		_, err := source.ReadContext(readCtx, make([]byte, 1))
		done <- err
	}()
	<-started
	stopRead()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Unix stream read = %v, want cancellation", err)
		}
	case <-time.After(3 * time.Second):
		_ = client.Close()
		<-done
		t.Fatal("Unix stream cancellation did not unblock")
	}
	if _, err := server.Write([]byte("bundle")); err != nil {
		t.Fatal(err)
	}
	if err := server.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	data, err := io.ReadAll(contextBundleReader{ctx, source})
	if err != nil || string(data) != "bundle" {
		t.Fatalf("Unix stream receipt = %q, %v", data, err)
	}

	packetAddr := &net.UnixAddr{Name: filepath.Join(dir, "packet"), Net: "unixgram"}
	packet, err := net.ListenUnixgram("unixgram", packetAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer packet.Close()
	if _, err := NewStreamBundleSource(packet); err == nil {
		t.Fatal("Unix datagram accepted as a stream")
	}
}

func TestImportCancellationHelperProcess(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_BLOCKED_IMPORT") != "1" {
		return
	}
	if _, err := os.Stdout.Write([]byte("R")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal(err)
	}
}

func TestImportVerifiedPackCancellationClassification(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	revoked := errors.New("synthetic revocation")
	started, done := make(chan error, 1), make(chan error, 1)
	go func() {
		done <- importVerifiedPack(ctx, func() error {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestImportCancellationHelperProcess$")
			cmd.Env = append(os.Environ(), "COMMANDER_TEST_BLOCKED_IMPORT=1")
			cmd.Stdin = reader
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				started <- err
				return err
			}
			if err := cmd.Start(); err != nil {
				started <- err
				return err
			}
			_, err = io.ReadFull(stdout, make([]byte, 1))
			started <- err
			if err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return err
			}
			return cmd.Wait()
		})
	}()
	select {
	case err := <-started:
		if err != nil {
			cancel(revoked)
			<-done
			t.Fatalf("import subprocess did not start: %v", err)
		}
	case <-time.After(10 * time.Second):
		cancel(revoked)
		<-done
		t.Fatal("import subprocess did not start")
	}
	cancel(revoked)
	select {
	case err := <-done:
		var exitErr *exec.ExitError
		if !errors.Is(err, context.Canceled) || !errors.Is(err, revoked) || !errors.As(err, &exitErr) {
			t.Fatalf("got %v, want cancellation, its cause and the process error", err)
		}
	case <-time.After(3 * time.Second):
		_ = writer.Close()
		<-done
		t.Fatal("canceled import subprocess did not exit")
	}

	after, stop := context.WithCancel(context.Background())
	imported := false
	err = importVerifiedPack(after, func() error {
		imported = true
		stop()
		return nil
	})
	if !imported || !errors.Is(err, context.Canceled) {
		t.Fatalf("successful import followed by cancellation = %v", err)
	}

	expiryCause := errors.New("synthetic deadline cause")
	expired, stopDeadline := context.WithDeadlineCause(context.Background(), time.Unix(0, 0), expiryCause)
	defer stopDeadline()
	called := false
	err = importVerifiedPack(expired, func() error { called = true; return nil })
	if called || !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, expiryCause) {
		t.Fatalf("expired import ran or was misclassified: %v", err)
	}
}
