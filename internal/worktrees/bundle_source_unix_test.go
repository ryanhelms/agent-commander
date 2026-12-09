//go:build darwin || linux

package worktrees

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// This test wrapper reports readiness only after a real socket read returned
// EAGAIN and then uses the Go netpoller's deadline-aware wait on that socket.
type observedBlockedConn struct {
	net.Conn
	raw     syscall.RawConn
	blocked chan struct{}
	once    sync.Once
}

func (c *observedBlockedConn) Read(p []byte) (int, error) {
	var n int
	var readErr error
	err := c.raw.Read(func(fd uintptr) bool {
		n, readErr = unix.Read(int(fd), p)
		if errors.Is(readErr, unix.EAGAIN) || errors.Is(readErr, unix.EWOULDBLOCK) {
			c.once.Do(func() { close(c.blocked) })
			return false
		}
		return true
	})
	if err != nil {
		return 0, err
	}
	return n, readErr
}

func TestStreamBundleSourceCancelsBlockedSocket(t *testing.T) {
	for _, network := range []string{"tcp", "unix"} {
		t.Run(network, func(t *testing.T) {
			var client, server net.Conn
			if network == "tcp" {
				client, server = tcpPair(t)
			} else {
				dir, err := os.MkdirTemp("/tmp", "ac-bundle-blocked-")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.RemoveAll(dir) })
				addr := &net.UnixAddr{Name: filepath.Join(dir, "socket"), Net: "unix"}
				listener, err := net.ListenUnix("unix", addr)
				if err != nil {
					t.Fatal(err)
				}
				defer listener.Close()
				client, err = net.DialUnix("unix", nil, addr)
				if err != nil {
					t.Fatal(err)
				}
				server, err = listener.AcceptUnix()
				if err != nil {
					client.Close()
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
			}
			source, err := NewStreamBundleSource(client)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := client.(syscall.Conn).SyscallConn()
			if err != nil {
				t.Fatal(err)
			}
			observed := &observedBlockedConn{Conn: client, raw: raw, blocked: make(chan struct{})}
			source.(*streamBundleSource).conn = observed
			base, deadlineCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer deadlineCancel()
			ctx, cancel := context.WithCancelCause(base)
			defer cancel(nil)
			revoked := errors.New("synthetic revocation")
			done := make(chan error, 1)
			go func() {
				_, err := source.ReadContext(ctx, make([]byte, 2))
				done <- err
			}()
			select {
			case <-observed.blocked:
			case <-time.After(3 * time.Second):
				cancel(revoked)
				<-done
				t.Fatal("socket did not report an empty, blocked read")
			}
			select {
			case err := <-done:
				t.Fatalf("socket read returned before cancellation: %v", err)
			default:
			}
			cancel(revoked)
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) || !errors.Is(err, revoked) {
					t.Fatalf("got %v, want cancellation and its cause", err)
				}
			case <-time.After(3 * time.Second):
				_ = client.Close()
				<-done
				t.Fatal("cancellation did not unblock the socket")
			}
			if _, err := server.Write([]byte("ok")); err != nil {
				t.Fatal(err)
			}
			next, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			buf := make([]byte, 2)
			n, err := source.ReadContext(next, buf)
			if err != nil || n != len(buf) || string(buf) != "ok" {
				t.Fatalf("stream reuse = %q, %v", buf[:n], err)
			}
		})
	}
}

func TestReceiveStandalonePreservesCancellationCauseDuringGitInspection(t *testing.T) {
	target, worker, revision, data := returnFixture(t)
	scratch := t.TempDir()
	dir := t.TempDir()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	fifo, ready := filepath.Join(dir, "block"), filepath.Join(dir, "ready")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
	shim := "#!/bin/sh\nfor arg in \"$@\"; do\n" +
		"  if [ \"$arg\" = --is-shallow-repository ]; then\n" +
		"    : > " + quote(ready) + "\n    exec /bin/cat " + quote(fifo) + "\n  fi\ndone\n" +
		"exec " + quote(realGit) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	base, deadlineCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer deadlineCancel()
	ctx, cancel := context.WithCancelCause(base)
	defer cancel(nil)
	revoked := errors.New("synthetic revocation")
	done := make(chan error, 1)
	go func() {
		done <- ReceiveStandalone(ctx, target, worker, revision, scratch, testMemoryBundle{bytes.NewReader(data)})
	}()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			t.Fatalf("receipt returned before Git inspection: %v", err)
		case <-timer.C:
			cancel(revoked)
			<-done
			t.Fatal("Git inspection did not reach the barrier")
		default:
			runtime.Gosched()
		}
	}
	cancel(revoked)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !errors.Is(err, revoked) || !strings.Contains(err.Error(), "shallow or unavailable") {
			t.Fatalf("got %v, want Git inspection error, cancellation and its cause", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled Git inspection did not return")
	}
	assertReceiptClean(t, scratch, target, revision)
}
