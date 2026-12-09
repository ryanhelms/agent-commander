package main

import (
	"bytes"
	"context"
	"errors"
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

	"agentcommander/internal/localapi"
)

func TestNetworkSubmitCommandBindingAndFailures(t *testing.T) {
	cmd, ok := findCommand("network-submit")
	if !ok || cmd.run == nil {
		t.Fatal("network-submit not registered")
	}
	dir, err := os.MkdirTemp("/tmp", "ac-submit-cli-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "device.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/coordinator/submit" || r.Header.Get("Authorization") != "Bearer token" || r.Header.Get("X-Commander-Run") != "run" || r.Header.Get("X-Commander-Worker") != "actor" {
			t.Error("invalid coordinator proof")
		}
		b, _ := io.ReadAll(r.Body)
		if !bytes.Contains(b, []byte(`9007199254740993`)) {
			t.Errorf("rounded body: %s", b)
		}
		io.WriteString(w, `{"ok":true,"data":{"id":"stable"}}`)
	})}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })
	client := localapi.New(socket, "token")
	good := `{"id":"stable","targets":[{"resource":"r","action":"a","payload":{"n":9007199254740993}}]}`
	var out bytes.Buffer
	if err := networkSubmit(t.Context(), client, "run", "actor", strings.NewReader(good), &out); err != nil || out.String() != `{"ok":true,"data":{"id":"stable"}}` {
		t.Fatalf("submit=%s %v", out.String(), err)
	}
	// The CLI bounds raw stdin independently of the device's encoded-body
	// limit; the exact raw boundary may still encode to a small request.
	exact := good + strings.Repeat(" ", networkSubmitStdinLimit-len(good))
	if err := networkSubmit(t.Context(), client, "run", "actor", strings.NewReader(exact), io.Discard); err != nil {
		t.Fatalf("stdin boundary rejected: %v", err)
	}
	for _, raw := range []string{"", `{}`, `{"id":null,"targets":[]}`, `{"id":"x","targets":[{"resource":"r","action":"a","payload":null}]}`, `{"id":"x","targets":[{"resource":"r","action":"a","payload":{"n":1e400}}]}`, `{"id":"x","targets":[{"resource":"r","action":"a","payload":{"x":1,"\u0078":2}}]}`, strings.Repeat(" ", networkSubmitStdinLimit+1)} {
		if err := networkSubmit(t.Context(), client, "run", "actor", strings.NewReader(raw), io.Discard); err == nil || strings.Contains(err.Error(), "may have occurred") {
			t.Fatalf("invalid input result %.100s: %v", raw, err)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("invalid input reached device: %d calls", calls.Load())
	}
}

func TestNetworkSubmitStdinCancellationAndClosure(t *testing.T) {
	file, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	defer file.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- networkSubmit(ctx, localapi.New("/missing", "token"), "run", "actor", cancellableStdin{ctx: ctx, file: file}, io.Discard)
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked stdin did not cancel")
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := networkSubmit(t.Context(), localapi.New("/missing", "token"), "run", "actor", cancellableStdin{ctx: t.Context(), file: file}, io.Discard); err == nil {
		t.Fatal("closed stdin accepted")
	}
}

func TestNetworkSubmitCancellationAfterAdmission(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-submit-cancel-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	var calls atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); close(entered); <-r.Context().Done() })}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	var output bytes.Buffer
	go func() {
		done <- networkSubmit(ctx, localapi.New(socket, "token"), "run", "actor", strings.NewReader(`{"id":"x","targets":[]}`), &output)
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not reach device")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), `"x"`) || !strings.Contains(err.Error(), "may have occurred") || !strings.Contains(err.Error(), "network-receipt") {
			t.Fatalf("cancel error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("request did not cancel")
	}
	if calls.Load() != 1 || output.Len() != 0 {
		t.Fatalf("unexpected retry or output: calls=%d output=%q", calls.Load(), output.String())
	}
}

// Both a short nil write and a failing write must retain the original cause.
type networkSubmitPartialWriter struct{ err error }

func (w networkSubmitPartialWriter) Write(p []byte) (int, error) { return len(p) / 2, w.err }

func TestNetworkSubmitOutputFailureReportsID(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-submit-output-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		io.WriteString(w, `{"ok":true,"data":{"id":"stable"}}`)
	})}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })
	for _, tc := range []struct {
		name   string
		writer io.Writer
		cause  error
	}{{"short", networkSubmitPartialWriter{}, io.ErrShortWrite}, {"failure", networkSubmitPartialWriter{io.ErrClosedPipe}, io.ErrClosedPipe}} {
		t.Run(tc.name, func(t *testing.T) {
			err := networkSubmit(t.Context(), localapi.New(socket, "token"), "run", "actor", strings.NewReader(`{"id":"stable","targets":[]}`), tc.writer)
			if !errors.Is(err, tc.cause) || !strings.Contains(err.Error(), `"stable"`) || !strings.Contains(err.Error(), "may have occurred") || !strings.Contains(err.Error(), "network-receipt") {
				t.Fatalf("output failure: %v", err)
			}
		})
	}
	if calls.Load() != 2 {
		t.Fatalf("unexpected retries: %d", calls.Load())
	}
}

func TestNetworkSubmitAcceptedThenDisconnectReportsID(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-submit-disconnect-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.Copy(io.Discard, r.Body)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	})}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })
	err = networkSubmit(t.Context(), localapi.New(socket, "token"), "run", "actor", strings.NewReader(`{"id":"lost-reply","targets":[]}`), io.Discard)
	if err == nil || !strings.Contains(err.Error(), `"lost-reply"`) || !strings.Contains(err.Error(), "may have occurred") || !strings.Contains(err.Error(), "network-receipt") || calls.Load() != 1 {
		t.Fatalf("disconnect: %v calls=%d", err, calls.Load())
	}
}

func TestNetworkSubmitClosedStdoutReportsID(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-submit-sigpipe-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	accepted, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		close(accepted)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, `{"ok":true,"data":{"id":"stable"}}`)
	})}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestNetworkSubmitCLIChild$")
	cmd.Env = append(os.Environ(), "AC_TEST_NETWORK_SUBMIT_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "COMMANDER_NETWORK_SOCKET="+socket, "AGENT_COMMANDER_ROLE=coordinator", "AGENT_COMMANDER_RUN_ID=run", "AGENT_COMMANDER_WORKER_ID=actor", "AGENT_COMMANDER_TOKEN=token")
	cmd.Stdin = strings.NewReader(`{"id":"stable","targets":[]}`)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-accepted:
	case <-ctx.Done():
		t.Fatal("request not accepted")
	}
	if err := stdout.Close(); err != nil {
		t.Fatal(err)
	}
	close(release)
	err = cmd.Wait()
	if err == nil || ctx.Err() != nil || !strings.Contains(stderr.String(), `"stable"`) || !strings.Contains(stderr.String(), "may have occurred") || !strings.Contains(stderr.String(), "network-receipt") || calls.Load() != 1 {
		t.Fatalf("closed stdout: stderr=%q err=%v calls=%d", stderr.String(), err, calls.Load())
	}
}

func TestNetworkSubmitSignalCancelsOpenStdin(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-submit-signal-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) })}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestNetworkSubmitCLIChild$")
			cmd.Env = append(os.Environ(), "AC_TEST_NETWORK_SUBMIT_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "COMMANDER_NETWORK_SOCKET="+socket, "AGENT_COMMANDER_ROLE=coordinator", "AGENT_COMMANDER_RUN_ID=run", "AGENT_COMMANDER_WORKER_ID=actor", "AGENT_COMMANDER_TOKEN=token")
			var output bytes.Buffer
			cmd.Stdout = &output
			cmd.Stderr = &output
			startChildReadingStdin(t, ctx, cmd)
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err == nil || ctx.Err() != nil || !strings.Contains(output.String(), "context canceled") || strings.Contains(output.String(), "may have occurred") {
				t.Fatalf("signal result %s %v", output.String(), err)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("canceled stdin dispatched %d requests", calls.Load())
	}
}
