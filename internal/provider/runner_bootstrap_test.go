package provider

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// These checks are synthetic and do not establish placement or peer authority.
func runnerBootstrapFixture(t *testing.T) (*net.UnixListener, string, runnerBootstrapChecks) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ac-bootstrap-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "socket")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	checks := runnerBootstrapChecks{
		placement: func(context.Context, *net.UnixListener) error { return nil },
		peer:      func(context.Context, *net.UnixConn) error { return nil },
		lease:     func(context.Context) error { return nil },
		cleanup: func() error {
			current, err := os.Lstat(path)
			if err != nil || !os.SameFile(info, current) {
				return errors.New("fixture socket identity changed")
			}
			return os.Remove(path)
		},
	}
	return listener, path, checks
}

type runnerBootstrapResult struct {
	outcome runnerBootstrapOutcome
	err     error
}

func startRunnerBootstrap(ctx context.Context, listener *net.UnixListener, payload []byte, checks runnerBootstrapChecks, write func(net.Conn, []byte) (int, error)) <-chan runnerBootstrapResult {
	done := make(chan runnerBootstrapResult, 1)
	go func() {
		outcome, err := serveRunnerBootstrap(ctx, listener, payload, checks, write)
		done <- runnerBootstrapResult{outcome, err}
	}()
	return done
}

func dialRunnerBootstrap(t *testing.T, path string) *net.UnixConn {
	t.Helper()
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func waitRunnerBootstrap(t *testing.T, done <-chan runnerBootstrapResult) runnerBootstrapResult {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(3 * time.Second):
		t.Fatal("runner bootstrap did not return")
		return runnerBootstrapResult{}
	}
}

func TestRunnerBootstrapWritesOneFrameAndRejectsDuplicates(t *testing.T) {
	listener, path, checks := runnerBootstrapFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	checks.peer = func(ctx context.Context, _ *net.UnixConn) error {
		close(entered)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	var leases atomic.Int32
	checks.lease = func(context.Context) error { leases.Add(1); return nil }
	payload := []byte("synthetic-bootstrap-value-never-a-real-token")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startRunnerBootstrap(ctx, listener, payload, checks, nil)
	first := dialRunnerBootstrap(t, path)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("peer verification did not begin")
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 || entries[0].Type()&os.ModeSocket == 0 {
		t.Fatalf("handoff created unexpected files: %d %v", len(entries), err)
	}
	second := dialRunnerBootstrap(t, path)
	close(release)
	frame := make([]byte, 8+len(payload))
	if _, err := io.ReadFull(first, frame); err != nil {
		t.Fatal(err)
	}
	if string(frame[:4]) != "ACB1" || binary.BigEndian.Uint32(frame[4:8]) != uint32(len(payload)) || !bytes.Equal(frame[8:], payload) {
		t.Fatal("incorrect bootstrap frame")
	}
	got := waitRunnerBootstrap(t, done)
	if got.outcome != runnerBootstrapFrameWritten || got.err != nil || leases.Load() != 2 {
		t.Fatalf("handoff result: %v %v lease checks=%d", got.outcome, got.err, leases.Load())
	}
	var one [1]byte
	if n, err := second.Read(one[:]); n != 0 || err == nil {
		t.Fatal("duplicate peer received data")
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket not cleaned: %v", err)
	}
	for _, item := range append(os.Args, os.Environ()...) {
		if bytes.Contains([]byte(item), payload) {
			t.Fatal("synthetic payload appeared in argv or environment")
		}
	}
	entries, err = os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 0 {
		t.Fatalf("unexpected fixture files after handoff: %d %v", len(entries), err)
	}
}

func TestRunnerBootstrapRejectsChangedLeaseAndPartialWrite(t *testing.T) {
	for _, partial := range []bool{false, true} {
		name := "lease_revoked"
		if partial {
			name = "partial_write"
		}
		t.Run(name, func(t *testing.T) {
			listener, path, checks := runnerBootstrapFixture(t)
			var calls atomic.Int32
			checks.lease = func(context.Context) error {
				if calls.Add(1) == 2 && !partial {
					return errors.New("fixture lease revoked")
				}
				return nil
			}
			writeFault := errors.New("fixture partial write")
			var write func(net.Conn, []byte) (int, error)
			if partial {
				write = func(conn net.Conn, frame []byte) (int, error) {
					n, err := conn.Write(frame[:9])
					return n, errors.Join(err, writeFault)
				}
			}
			done := startRunnerBootstrap(context.Background(), listener, []byte("synthetic"), checks, write)
			conn := dialRunnerBootstrap(t, path)
			var data [16]byte
			n, err := conn.Read(data[:])
			if partial && (n == 0 || err != nil && err != io.EOF) {
				t.Fatalf("partial frame was not observed: %d %v", n, err)
			}
			if !partial && (n != 0 || err == nil) {
				t.Fatal("revoked lease received data")
			}
			got := waitRunnerBootstrap(t, done)
			if partial {
				if got.outcome != runnerBootstrapUncertain || !errors.Is(got.err, writeFault) {
					t.Fatalf("partial outcome: %v %v", got.outcome, got.err)
				}
			} else if got.outcome != runnerBootstrapNotSent || got.err == nil {
				t.Fatalf("lease outcome: %v %v", got.outcome, got.err)
			}
		})
	}
}

func TestRunnerBootstrapCancellationAndAttemptLimit(t *testing.T) {
	t.Run("accept_timeout", func(t *testing.T) {
		listener, path, checks := runnerBootstrapFixture(t)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		got := waitRunnerBootstrap(t, startRunnerBootstrap(ctx, listener, []byte("synthetic"), checks, nil))
		if got.outcome != runnerBootstrapNotSent || !errors.Is(got.err, context.DeadlineExceeded) {
			t.Fatalf("timeout outcome: %v %v", got.outcome, got.err)
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("timeout left socket: %v", err)
		}
	})
	t.Run("cancel_during_verification", func(t *testing.T) {
		listener, path, checks := runnerBootstrapFixture(t)
		entered := make(chan struct{})
		checks.peer = func(ctx context.Context, _ *net.UnixConn) error { close(entered); <-ctx.Done(); return ctx.Err() }
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		done := startRunnerBootstrap(ctx, listener, []byte("synthetic"), checks, nil)
		conn := dialRunnerBootstrap(t, path)
		<-entered
		cause := errors.New("fixture canceled")
		cancel(cause)
		var data [1]byte
		if n, err := conn.Read(data[:]); n != 0 || err == nil {
			t.Fatal("canceled peer received data")
		}
		got := waitRunnerBootstrap(t, done)
		if got.outcome != runnerBootstrapNotSent || !errors.Is(got.err, context.Canceled) || !errors.Is(got.err, cause) {
			t.Fatalf("cancel outcome: %v %v", got.outcome, got.err)
		}
	})
	t.Run("rejected_attempt_cap", func(t *testing.T) {
		listener, path, checks := runnerBootstrapFixture(t)
		checks.peer = func(context.Context, *net.UnixConn) error { return errRunnerBootstrapDenied }
		done := startRunnerBootstrap(context.Background(), listener, []byte("synthetic"), checks, nil)
		for range runnerBootstrapAttempts {
			conn := dialRunnerBootstrap(t, path)
			var data [1]byte
			if n, err := conn.Read(data[:]); n != 0 || err == nil {
				t.Fatal("rejected peer received data")
			}
		}
		got := waitRunnerBootstrap(t, done)
		if got.outcome != runnerBootstrapNotSent || !errors.Is(got.err, errRunnerBootstrapDenied) {
			t.Fatalf("attempt cap: %v %v", got.outcome, got.err)
		}
	})
}

func TestRunnerBootstrapCleanupFailureIsUncertain(t *testing.T) {
	listener, path, checks := runnerBootstrapFixture(t)
	cleanup := checks.cleanup
	failure := errors.New("fixture cleanup failed")
	checks.cleanup = func() error { return errors.Join(cleanup(), failure) }
	done := startRunnerBootstrap(context.Background(), listener, []byte("synthetic"), checks, nil)
	conn := dialRunnerBootstrap(t, path)
	if _, err := io.ReadAll(conn); err != nil {
		t.Fatal(err)
	}
	got := waitRunnerBootstrap(t, done)
	if got.outcome != runnerBootstrapUncertain || !errors.Is(got.err, failure) {
		t.Fatalf("cleanup outcome: %v %v", got.outcome, got.err)
	}
}

func TestRunnerBootstrapRechecksPlacementBeforeWriting(t *testing.T) {
	listener, path, checks := runnerBootstrapFixture(t)
	var calls atomic.Int32
	failure := errors.New("fixture placement changed")
	checks.placement = func(context.Context, *net.UnixListener) error {
		if calls.Add(1) == 2 {
			return failure
		}
		return nil
	}
	done := startRunnerBootstrap(context.Background(), listener, []byte("synthetic"), checks, nil)
	conn := dialRunnerBootstrap(t, path)
	var data [1]byte
	if n, err := conn.Read(data[:]); n != 0 || err == nil {
		t.Fatal("changed placement received data")
	}
	got := waitRunnerBootstrap(t, done)
	if got.outcome != runnerBootstrapNotSent || !errors.Is(got.err, failure) || calls.Load() != 2 {
		t.Fatalf("changed placement outcome: %v %v checks=%d", got.outcome, got.err, calls.Load())
	}
}

func TestRunnerBootstrapRequiresChecksAndBoundsPayload(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*runnerBootstrapChecks) []byte
	}{
		{"missing_placement", func(c *runnerBootstrapChecks) []byte { c.placement = nil; return []byte("x") }},
		{"missing_peer", func(c *runnerBootstrapChecks) []byte { c.peer = nil; return []byte("x") }},
		{"missing_lease", func(c *runnerBootstrapChecks) []byte { c.lease = nil; return []byte("x") }},
		{"missing_cleanup", func(c *runnerBootstrapChecks) []byte { c.cleanup = nil; return []byte("x") }},
		{"empty", func(*runnerBootstrapChecks) []byte { return nil }},
		{"oversized", func(*runnerBootstrapChecks) []byte { return make([]byte, runnerBootstrapLimit+1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, path, checks := runnerBootstrapFixture(t)
			payload := tc.edit(&checks)
			got, err := serveRunnerBootstrap(context.Background(), listener, payload, checks, nil)
			if got != runnerBootstrapNotSent || err == nil {
				t.Fatalf("invalid config: %v %v", got, err)
			}
			_, statErr := os.Lstat(path)
			if tc.name == "missing_cleanup" {
				if statErr != nil {
					t.Fatalf("missing cleanup unexpectedly removed socket: %v", statErr)
				}
			} else if !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("invalid config left socket: %v", statErr)
			}
		})
	}
}

func TestRunnerBootstrapMissingCleanupDoesNotUnlinkReplacement(t *testing.T) {
	listener, path, checks := runnerBootstrapFixture(t)
	checks.cleanup = nil
	if err := os.Rename(path, path+"-original"); err != nil {
		t.Fatal(err)
	}
	const replacement = "fixture replacement"
	if err := os.WriteFile(path, []byte(replacement), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := serveRunnerBootstrap(context.Background(), listener, []byte("synthetic"), checks, nil)
	if got != runnerBootstrapNotSent || err == nil {
		t.Fatalf("missing cleanup: %v %v", got, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != replacement {
		t.Fatalf("replacement altered or removed: %q %v", data, err)
	}
}
