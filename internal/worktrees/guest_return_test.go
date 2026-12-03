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
	"strings"
	"testing"
	"time"
)

type guestSinkFunc func(context.Context, []byte) (int, error)

func (f guestSinkFunc) WriteContext(ctx context.Context, p []byte) (int, error) { return f(ctx, p) }

func guestFixture(t *testing.T) (Git, Checkout, Checkout, string) {
	t.Helper()
	repo, target := makeRepository(t)
	worker, err := PrepareStandalone(context.Background(), target, filepath.Join(t.TempDir(), "worker"), "guest-one")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"config", "user.name", "Guest"}, {"config", "user.email", "guest@example.test"}} {
		if _, err := git(context.Background(), worker.Path, args...); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, worker.Path, "guest-change", "guest result")
	revision, err := Commit(context.Background(), worker, "guest change", []string{"guest-change"})
	if err != nil {
		t.Fatal(err)
	}
	return repo, target, worker, revision
}

func guestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestGuestReturnRoundTrip(t *testing.T) {
	repo, target, worker, revision := guestFixture(t)
	var data bytes.Buffer
	sink := guestSinkFunc(func(ctx context.Context, p []byte) (int, error) { return data.Write(p) })
	scratch := t.TempDir()
	got, err := ProduceStandalone(guestContext(t), worker, scratch, sink)
	if err != nil || got != revision {
		t.Fatalf("produce: %q %v", got, err)
	}
	entries, err := os.ReadDir(scratch)
	if err != nil || len(entries) != 0 {
		t.Fatalf("scratch remains: %v %v", entries, err)
	}
	if err := receiveStandaloneBytes(context.Background(), target, worker, got, t.TempDir(), data.Bytes()); err != nil {
		t.Fatal(err)
	}
	candidate := repo.Prepare(context.Background(), target, "i-guest-return", []string{got}, []string{"sh", "-c", "test -f guest-change"})
	if candidate.Status != "tested" {
		t.Fatalf("integration: %+v", candidate)
	}
	current, err := Source(context.Background(), target.Path)
	if err != nil || current != target {
		t.Fatalf("host checkout changed: %+v %v", current, err)
	}
}

func TestGuestReturnRejectsInvalidAndOversize(t *testing.T) {
	_, _, worker, _ := guestFixture(t)
	var data bytes.Buffer
	sink := guestSinkFunc(func(ctx context.Context, p []byte) (int, error) { return data.Write(p) })
	for _, tc := range []struct {
		name       string
		assignment Checkout
		scratch    string
		limit      int64
	}{
		{"branch", Checkout{Path: worker.Path, Branch: "commander/other", Base: worker.Base}, t.TempDir(), maxStandaloneBundleBytes},
		{"base", Checkout{Path: worker.Path, Branch: worker.Branch, Base: strings.Repeat("0", len(worker.Base))}, t.TempDir(), maxStandaloneBundleBytes},
		{"scratch", worker, worker.Path, maxStandaloneBundleBytes},
		{"oversize", worker, t.TempDir(), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data.Reset()
			if _, err := produceStandalone(guestContext(t), tc.assignment, tc.scratch, sink, tc.limit); err == nil {
				t.Fatal("accepted invalid bundle")
			}
			if data.Len() != 0 {
				t.Fatal("wrote rejected bundle")
			}
			if tc.name != "scratch" {
				entries, err := os.ReadDir(tc.scratch)
				if err != nil || len(entries) != 0 {
					t.Fatalf("scratch remains: %v %v", entries, err)
				}
			}
		})
	}
	if _, err := ProduceStandalone(context.Background(), worker, t.TempDir(), sink); err == nil {
		t.Fatal("accepted no deadline")
	}
	var nilSink guestSinkFunc
	if _, err := ProduceStandalone(guestContext(t), worker, t.TempDir(), nilSink); err == nil {
		t.Fatal("accepted nil sink")
	}
}

func TestGuestReturnSinkFailureAndCancellation(t *testing.T) {
	_, _, worker, _ := guestFixture(t)
	failure := errors.New("synthetic transport failure")
	scratch := t.TempDir()
	_, err := ProduceStandalone(guestContext(t), worker, scratch, guestSinkFunc(func(_ context.Context, p []byte) (int, error) { return min(1, len(p)), failure }))
	if !errors.Is(err, failure) {
		t.Fatalf("missing error: %v", err)
	}
	entries, err := os.ReadDir(scratch)
	if err != nil || len(entries) != 0 {
		t.Fatalf("scratch remains: %v %v", entries, err)
	}
	ctx, cancel := context.WithCancelCause(guestContext(t))
	cause := errors.New("synthetic lease ended")
	entered := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, e := ProduceStandalone(ctx, worker, scratch, guestSinkFunc(func(ctx context.Context, p []byte) (int, error) { close(entered); <-ctx.Done(); return 0, ctx.Err() }))
		done <- e
	}()
	<-entered
	cancel(cause)
	if err := <-done; !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
		t.Fatalf("missing cancellation: %v", err)
	}
	entries, err = os.ReadDir(scratch)
	if err != nil || len(entries) != 0 {
		t.Fatalf("scratch remains: %v %v", entries, err)
	}
	_, err = ProduceStandalone(guestContext(t), worker, scratch, guestSinkFunc(func(context.Context, []byte) (int, error) { return 0, nil }))
	if !errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("missing no-progress error: %v", err)
	}
}

func TestGuestReturnStreamSink(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	sink, err := NewStreamBundleSink(client)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 1)
	go func() { b := make([]byte, 3); _, _ = io.ReadFull(server, b); got <- string(b) }()
	if n, err := sink.WriteContext(guestContext(t), []byte("abc")); n != 3 || err != nil {
		t.Fatalf("write: %d %v", n, err)
	}
	if <-got != "abc" {
		t.Fatal("wrong payload")
	}
	ctx, cancel := context.WithCancelCause(guestContext(t))
	cause := errors.New("revoked")
	cancel(cause)
	if _, err := sink.WriteContext(ctx, []byte("x")); !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
		t.Fatalf("cancellation: %v", err)
	}
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	if _, err := NewStreamBundleSink(left); err == nil {
		t.Fatal("accepted unsupported stream")
	}
}

func TestGuestReturnStreamToHostReceiver(t *testing.T) {
	_, target, worker, revision := guestFixture(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.DialTCP("tcp", nil, listener.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	sink, err := NewStreamBundleSink(client)
	if err != nil {
		t.Fatal(err)
	}
	source, err := NewStreamBundleSource(server)
	if err != nil {
		t.Fatal(err)
	}
	ctx := guestContext(t)
	done := make(chan error, 1)
	scratch := t.TempDir()
	go func() { done <- ReceiveStandalone(ctx, target, worker, revision, scratch, source) }()
	got, produceErr := ProduceStandalone(ctx, worker, t.TempDir(), sink)
	closeErr := client.CloseWrite()
	if produceErr != nil || closeErr != nil || got != revision {
		t.Fatalf("produce: %s %v %v", got, produceErr, closeErr)
	}
	if err := <-done; err != nil {
		t.Fatalf("receive: %v", err)
	}
}

func TestGuestReturnStreamSinkCancelsBlockedWrite(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.DialTCP("tcp", nil, listener.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.SetWriteBuffer(4096); err != nil {
		t.Fatal(err)
	}
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	sink, err := NewStreamBundleSink(client)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancelCause(guestContext(t))
	cause := errors.New("revocation")
	done := make(chan error, 1)
	go func() { _, err := sink.WriteContext(ctx, make([]byte, 32<<20)); done <- err }()
	one := make([]byte, 1)
	if _, err := io.ReadFull(server, one); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		t.Fatalf("write completed before cancellation: %v", err)
	default:
	}
	cancel(cause)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
			t.Fatalf("cancellation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("blocked write did not stop")
	}
}

// A short-lived child inherits Git's output pipe. It exits by itself and
// writes a completion marker, so this test never signals an unverified PID.
func TestGuestReturnGitBoundsInheritedOutput(t *testing.T) {
	for _, mode := range []string{"cancel", "exit"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			started, ready, finished := filepath.Join(dir, "child-started"), filepath.Join(dir, "parent-ready"), filepath.Join(dir, "child-finished")
			quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
			last := "exit 0"
			if mode == "cancel" {
				last = "exec /bin/sleep 30"
			}
			script := "#!/bin/sh\n(: > " + quote(started) + "; /bin/sleep 3; : > " + quote(finished) + ") &\n: > " + quote(ready) + "\n" + last + "\n"
			if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			base, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			ctx, cancel := context.WithCancelCause(base)
			defer cancel(nil)
			cause := errors.New("synthetic revocation")
			done := make(chan error, 1)
			go func() { _, err := isolatedGit(ctx, dir, nil, nil, "status"); done <- err }()
			waitFor := func(path string) error {
				deadline := time.NewTimer(8 * time.Second)
				defer deadline.Stop()
				ticker := time.NewTicker(5 * time.Millisecond)
				defer ticker.Stop()
				for {
					if _, err := os.Stat(path); err == nil {
						return nil
					} else if !errors.Is(err, os.ErrNotExist) {
						return err
					}
					select {
					case <-ticker.C:
					case <-deadline.C:
						return errors.New("fixture marker timed out")
					}
				}
			}
			// Wait for the owned child even on a failed assertion; it naturally
			// exits after its short timer and never needs a PID-based signal.
			t.Cleanup(func() {
				if err := waitFor(finished); err != nil {
					t.Errorf("fixture child cleanup: %v", err)
				}
			})
			if err := waitFor(started); err != nil {
				cancel(cause)
				t.Fatal(err)
			}
			if err := waitFor(ready); err != nil {
				cancel(cause)
				t.Fatal(err)
			}
			if mode == "cancel" {
				cancel(cause)
			}
			select {
			case err := <-done:
				if mode == "cancel" {
					if !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
						t.Fatalf("missing cancellation cause: %v", err)
					}
				} else if !errors.Is(err, exec.ErrWaitDelay) {
					t.Fatalf("missing bounded drain error: %v", err)
				}
			case <-time.After(2 * time.Second):
				cancel(cause)
				t.Fatal("Git waited for its descendant's inherited pipe")
			}
		})
	}
}
