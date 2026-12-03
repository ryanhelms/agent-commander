package anonymouscommand

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCommandHelper(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_ANONYMOUS_CHILD") == "" {
		return
	}
	switch os.Getenv("COMMANDER_TEST_ANONYMOUS_CHILD") {
	case "read":
		f := os.NewFile(3, "configuration")
		if _, err := io.Copy(os.Stdout, f); err != nil {
			os.Exit(2)
		}
	case "blocked":
		_, _ = os.Stdout.Write([]byte("r"))
		time.Sleep(30 * time.Second)
	case "interrupt":
		notices := make(chan os.Signal, 1)
		signal.Notify(notices, os.Interrupt)
		_, _ = os.Stdout.Write([]byte("r"))
		<-notices
		os.Exit(7)
	case "exit":
	}
	os.Exit(0)
}

// Isolate closed standard descriptors and a possible SIGPIPE from the main
// test process. A regression closes the pipe reader before a synthetic write.
func TestCommandDeliveryWithClosedStandardDescriptors(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("anonymous descriptors are unsupported")
	}
	if mode := os.Getenv("COMMANDER_TEST_CLOSED_STDIO"); mode != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		warmRead, warmWrite, err := os.Pipe()
		if err != nil || warmRead.Close() != nil || warmWrite.Close() != nil {
			os.Exit(71)
		}
		var wantFD uintptr
		switch mode {
		case "stdout":
			wantFD = 1
			if os.Stdin.Close() != nil || os.Stdout.Close() != nil {
				os.Exit(71)
			}
		case "stderr":
			wantFD = 2
			if os.Stdout.Close() != nil || os.Stderr.Close() != nil {
				os.Exit(71)
			}
		default:
			os.Exit(79)
		}
		cmd, err := New(ctx, os.Args[0], bytes.Repeat([]byte{'x'}, 1<<20), 1<<20, "-test.run=^TestCommandHelper$")
		if err != nil {
			if cmd != nil || err.Error() != "cannot create anonymous configuration" {
				os.Exit(75)
			}
			// Both rejected descriptors must have been released.
			reader, writer, pipeErr := os.Pipe()
			if pipeErr != nil {
				os.Exit(76)
			}
			raw, rawErr := writer.SyscallConn()
			var reopened uintptr
			if rawErr != nil || raw.Control(func(value uintptr) { reopened = value }) != nil || reopened != wantFD {
				os.Exit(77)
			}
			if reader.Close() != nil || writer.Close() != nil {
				os.Exit(78)
			}
			os.Exit(0)
		}
		raw, err := cmd.writer.SyscallConn()
		var fd uintptr
		if err != nil || raw.Control(func(value uintptr) { fd = value }) != nil || fd != wantFD {
			os.Exit(72)
		}
		if cmd.reader.Close() != nil {
			os.Exit(73)
		}
		_, _ = cmd.writer.Write([]byte("x"))
		os.Exit(74)
	}
	for _, mode := range []string{"stdout", "stderr"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCommandDeliveryWithClosedStandardDescriptors$")
			child.Env = append(os.Environ(), "COMMANDER_TEST_CLOSED_STDIO="+mode)
			if output, err := child.CombinedOutput(); err != nil {
				t.Fatalf("closed-descriptor subprocess failed: %v: %s", err, output)
			}
		})
	}
}

func helper(t *testing.T, ctx context.Context, mode string, data []byte) *Command {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("anonymous descriptors are unsupported")
	}
	cmd, err := New(ctx, os.Args[0], data, 1<<20, "-test.run=^TestCommandHelper$")
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.SetEnv(append(os.Environ(), "COMMANDER_TEST_ANONYMOUS_CHILD="+mode)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Close() })
	return cmd
}

func TestCommandDeliversWithoutArgumentOrFile(t *testing.T) {
	value := []byte("fixture-configuration-value")
	cmd := helper(t, context.Background(), "read", value)
	for _, arg := range cmd.Arguments() {
		if strings.Contains(arg, string(value)) {
			t.Fatal("configuration appeared in arguments")
		}
	}
	var output bytes.Buffer
	if err := cmd.SetOutput(&output, nil); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil || !bytes.Equal(output.Bytes(), value) {
		t.Fatalf("delivery failed: %v", err)
	}
	if _, err := cmd.reader.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("read descriptor remained open")
	}
	if _, err := cmd.writer.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("write descriptor remained open")
	}
}

func TestCommandClosesBlockedDeliveryOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := helper(t, ctx, "blocked", bytes.Repeat([]byte{'x'}, 1<<20))
	ready, readyWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer ready.Close()
	defer readyWriter.Close()
	if err := cmd.SetOutput(readyWriter, nil); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = readyWriter.Close()
	var marker [1]byte
	if _, err := io.ReadFull(ready, marker[:]); err != nil || marker[0] != 'r' {
		t.Fatalf("child did not start: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled command succeeded")
		}
	case <-time.After(3 * time.Second):
		_ = cmd.Kill()
		_ = cmd.Close()
		<-done
		t.Fatal("cancellation left descriptor delivery blocked")
	}
}

func TestCommandRejectsInvalidSetupAndIncompleteDelivery(t *testing.T) {
	if _, err := New(context.Background(), os.Args[0], nil, 10); err == nil {
		t.Fatal("empty configuration accepted")
	}
	if _, err := New(context.Background(), os.Args[0], []byte("long"), 1); err == nil {
		t.Fatal("oversized configuration accepted")
	}
	cmd := helper(t, context.Background(), "exit", bytes.Repeat([]byte{'x'}, 1<<20))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("incomplete delivery succeeded")
	}
	closed := helper(t, context.Background(), "read", []byte("test"))
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	if err := closed.Start(); err == nil {
		t.Fatal("closed command started")
	}
}

func TestConcurrentStartAndWaitAreSerialized(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("anonymous descriptors are unsupported")
	}
	for i := 0; i < 10; i++ {
		cmd, err := New(context.Background(), "/usr/bin/true", []byte("test"), 10)
		if err != nil {
			t.Fatal(err)
		}
		var group sync.WaitGroup
		group.Add(2)
		var startErr, waitErr error
		go func() { defer group.Done(); startErr = cmd.Start() }()
		go func() { defer group.Done(); waitErr = cmd.Wait() }()
		group.Wait()
		if startErr != nil {
			t.Fatal(startErr)
		}
		// A Wait that arrived before Start is retryable; one that entered after
		// Start has already reaped the child, whether delivery succeeded or not.
		if !cmd.waiting {
			waitErr = cmd.Wait()
		}
		_ = waitErr
		_ = cmd.Close()
	}
}

func TestUnderlyingProcessLifecycleIsNotExposed(t *testing.T) {
	typ := reflect.TypeOf(&Command{})
	for _, name := range []string{"Run", "Output", "CombinedOutput"} {
		if _, ok := typ.MethodByName(name); ok {
			t.Fatalf("unsafe lifecycle method %s is exposed", name)
		}
	}
	if _, ok := typ.Elem().FieldByName("Cmd"); ok {
		t.Fatal("underlying command is exposed")
	}
}

func TestCommandConfigurationAndCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := helper(t, ctx, "blocked", []byte("fixture"))
	if err := cmd.SetDirectory(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := cmd.SetInputBytes([]byte("input")); err != nil {
		t.Fatal(err)
	}
	args := cmd.Arguments()
	if err := cmd.SetArguments(args); err != nil {
		t.Fatal(err)
	}
	args[0] = "changed"
	if cmd.Arguments()[0] == "changed" {
		t.Fatal("arguments were not copied")
	}
	if err := cmd.InterruptOnCancel(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.SetWaitDelay(time.Second); err != nil {
		t.Fatal(err)
	}
	ready, readyWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer ready.Close()
	defer readyWriter.Close()
	if err := cmd.SetEnv(append(os.Environ(), "COMMANDER_TEST_ANONYMOUS_CHILD=interrupt")); err != nil {
		t.Fatal(err)
	}
	if err := cmd.SetOutput(readyWriter, nil); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = readyWriter.Close()
	var marker [1]byte
	if _, err := io.ReadFull(ready, marker[:]); err != nil || marker[0] != 'r' {
		t.Fatalf("child did not start: %v", err)
	}
	if err := cmd.SetInputBytes(nil); err == nil {
		t.Fatal("input changed after start")
	}
	cancel()
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("interrupt was not received by child: %v", err)
	}
	if cmd.input != nil || cmd.cmd.Stdin != nil {
		t.Fatal("stdin copy remained after wait")
	}
}

func TestInterruptRequiresWaitDelay(t *testing.T) {
	cmd := helper(t, context.Background(), "read", []byte("fixture"))
	if err := cmd.InterruptOnCancel(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err == nil {
		t.Fatal("interrupt without wait delay was accepted")
	}
	if err := cmd.SetWaitDelay(time.Second); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestCloseBeforeStartClearsInput(t *testing.T) {
	cmd := helper(t, context.Background(), "read", []byte("fixture"))
	if err := cmd.SetInputBytes([]byte("fixture input")); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Close(); err != nil {
		t.Fatal(err)
	}
	if cmd.input != nil || cmd.cmd.Stdin != nil {
		t.Fatal("stdin copy remained after close")
	}
}

func TestStartFailureClosesDescriptorsAndInput(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("anonymous descriptors are unsupported")
	}
	cmd, err := New(context.Background(), "/definitely/missing/commander-child", []byte("fixture"), 128)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.SetInputBytes([]byte("input")); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err == nil {
		t.Fatal("missing executable started")
	}
	if _, err := cmd.reader.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("read descriptor remained open after failed start")
	}
	if _, err := cmd.writer.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("write descriptor remained open after failed start")
	}
	if cmd.input != nil || cmd.cmd.Stdin != nil {
		t.Fatal("stdin copy remained after failed start")
	}
}
