package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// startChildReadingStdin waits until the child consumes an incomplete JSON
// byte. Only the child reads the pipe, and its read path starts after run has
// installed the signal context. The writer stays open until test cleanup.
func startChildReadingStdin(t *testing.T, ctx context.Context, cmd *exec.Cmd) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = reader
	if err := cmd.Start(); err != nil {
		reader.Close()
		writer.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = writer.Close()
		_ = reader.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	if _, err := io.WriteString(writer, `{`); err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			t.Fatalf("child did not consume stdin: %v", err)
		}
		fds := []unix.PollFd{{Fd: int32(reader.Fd()), Events: unix.POLLIN}}
		_, err := unix.Poll(fds, 0)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			t.Fatalf("checking child stdin: events=%#x err=%v", fds[0].Revents, err)
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("child did not consume stdin: %v", ctx.Err())
		case <-ticker.C:
		}
	}
}

func TestStdinReadinessDelayedChild(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_STDIN_READINESS_CHILD") == "1" {
		time.Sleep(300 * time.Millisecond)
		var b [1]byte
		if _, err := io.ReadFull(os.Stdin, b[:]); err != nil {
			os.Exit(2)
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestStdinReadinessDelayedChild$")
	cmd.Env = append(os.Environ(), "COMMANDER_TEST_STDIN_READINESS_CHILD=1")
	started := time.Now()
	startChildReadingStdin(t, ctx, cmd)
	if elapsed := time.Since(started); elapsed < 250*time.Millisecond {
		t.Fatalf("reported readiness before the child consumed input: %v", elapsed)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}
