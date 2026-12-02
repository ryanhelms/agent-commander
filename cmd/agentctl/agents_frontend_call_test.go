package main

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
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type partialFrontendWriter struct{ err error }

func (w partialFrontendWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, w.err
	}
	return 1, w.err
}

func TestFrontendCallCLIChild(t *testing.T) {
	if os.Getenv("AC_FRONTEND_CALL_CHILD") != "1" {
		t.Skip("subprocess helper")
	}
	if err := run([]string{"call-frontend"}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestFrontendCallLiveMCPAndCLI(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-front-cli-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var creates atomic.Int32
	bodies := make(chan string, 2)
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer scoped" {
			http.Error(w, "denied", 403)
			return
		}
		switch r.URL.Path {
		case "/v1/workers/w/frontend-tools/ready":
			_, _ = io.WriteString(w, `{}`)
		case "/v1/workers/w/frontend-tools/calls":
			creates.Add(1)
			b, _ := io.ReadAll(r.Body)
			bodies <- string(b)
			_, _ = io.WriteString(w, `{"id":"ft-1"}`)
		case "/v1/workers/w/frontend-tools/calls/ft-1":
			_, _ = io.WriteString(w, `{"id":"ft-1","result":{"content":"picked","error":""}}`)
		default:
			http.NotFound(w, r)
		}
	})}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	for k, v := range map[string]string{"AGENT_COMMANDER_HOME": dir, "AGENT_COMMANDER_SOCKET": socket, "AGENT_COMMANDER_WORKER_ID": "w", "AGENT_COMMANDER_RUN_ID": "r", "AGENT_COMMANDER_TOKEN": "scoped", "AGENT_COMMANDER_ROLE": "worker"} {
		t.Setenv(k, v)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	child.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1")
	client := mcp.NewClient(&mcp.Implementation{Name: "frontend-call-parity", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: child}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var schema struct {
		Type       string `json:"type"`
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
		Required             []string `json:"required"`
		AdditionalProperties *bool    `json:"additionalProperties"`
	}
	found := false
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name == "commander_call_frontend" {
			raw, err := json.Marshal(tool.InputSchema)
			if err != nil || json.Unmarshal(raw, &schema) != nil {
				t.Fatalf("schema: %s %v", raw, err)
			}
			found = true
		}
	}
	if !found || schema.Type != "object" || len(schema.Properties) != 2 || schema.Properties["name"].Type != "string" || schema.Properties["arguments"].Type != "object" || len(schema.Required) != 2 || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
		t.Fatalf("schema %+v", schema)
	}
	const input = `{"name":"literal","arguments":{"n":9007199254740993,"text":"<a>"}}`
	got, err := callMCP(ctx, session, "commander_call_frontend", json.RawMessage(input))
	if err != nil || string(got) != "picked" {
		t.Fatalf("MCP %s %v", got, err)
	}
	mcpBody := <-bodies
	cmd, ok := findCommand("call-frontend")
	if !ok || cmd.run == nil {
		t.Fatal("missing CLI command")
	}
	c := exec.CommandContext(ctx, exe, "-test.run=^TestFrontendCallCLIChild$")
	c.Env = append(os.Environ(), "AC_FRONTEND_CALL_CHILD=1")
	c.Stdin = strings.NewReader(input)
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("CLI %s %v", out, err)
	}
	var result struct{ Content, Error string }
	if json.Unmarshal(out, &result) != nil || result.Content != "picked" || result.Error != "" {
		t.Fatalf("CLI result %s", out)
	}
	cliBody := <-bodies
	if cliBody != mcpBody || !strings.Contains(cliBody, "9007199254740993") {
		t.Fatalf("forwarding differs: MCP %s CLI %s", mcpBody, cliBody)
	}
	if creates.Load() != 2 {
		t.Fatalf("creates %d", creates.Load())
	}
}

func TestFrontendCallValidationAndErrorResult(t *testing.T) {
	for _, raw := range []string{"", `{} {}`, `[]`, `{}`, `{"name":null,"arguments":{}}`, `{"name":"x","arguments":null}`, `{"name":"x","arguments":[]}`, `{"name":"x","arguments":{},"extra":1}`, `{"name":"a","name":"b","arguments":{}}`, `{"NAME":"x","arguments":{}}`} {
		if callFrontend(t.Context(), nil, "w", "scoped", strings.NewReader(raw), io.Discard) == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	for _, raw := range []string{`{"name":"","arguments":{}}`, `{"arguments":{"n":9007199254740993},"name":"x"}`} {
		if err := validateFrontendInvocation([]byte(raw)); err != nil {
			t.Fatalf("refused %s: %v", raw, err)
		}
	}
	if err := callFrontend(t.Context(), nil, "w", "scoped", strings.NewReader(strings.Repeat(" ", frontendCallStdinLimit+1)), io.Discard); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("limit: %v", err)
	}
	if err := callFrontend(t.Context(), nil, "../other", "scoped", strings.NewReader(`{}`), io.Discard); err == nil {
		t.Fatal("invalid worker accepted")
	}
	dir, err := os.MkdirTemp("/tmp", "ac-front-err-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/calls") {
			_, _ = io.WriteString(w, `{"id":"ft-1"}`)
		} else {
			_, _ = io.WriteString(w, `{"result":{"content":"partial","error":"not available"}}`)
		}
	})}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	var out bytes.Buffer
	err = callFrontend(t.Context(), localapi.New(socket, "scoped"), "w", "scoped", strings.NewReader(`{"name":"x","arguments":{}}`), &out)
	if err == nil || !strings.Contains(err.Error(), "frontend tool returned an error") || !strings.Contains(out.String(), `"content":"partial"`) || !strings.Contains(out.String(), `"error":"not available"`) {
		t.Fatalf("app result %s %v", out.String(), err)
	}
}

func TestFrontendCallOutputFailureReportsKnownID(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-front-output-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var creates atomic.Int32
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/calls") {
			creates.Add(1)
			_, _ = io.WriteString(w, `{"id":"ft-1"}`)
			return
		}
		_, _ = io.WriteString(w, `{"result":{"content":"done","error":""}}`)
	})}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	for _, tc := range []struct {
		name   string
		writer partialFrontendWriter
		want   error
	}{
		{"failed partial", partialFrontendWriter{err: io.ErrClosedPipe}, io.ErrClosedPipe},
		{"silent short write", partialFrontendWriter{}, io.ErrShortWrite},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := callFrontend(t.Context(), localapi.New(socket, "scoped"), "w", "scoped", strings.NewReader(`{"name":"x","arguments":{}}`), tc.writer)
			if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), "frontend call ft-1") || !strings.Contains(err.Error(), "app action may have occurred") {
				t.Fatalf("write error: %v", err)
			}
		})
	}
	if creates.Load() != 2 {
		t.Fatalf("unexpected retries: %d creates", creates.Load())
	}
}

func TestFrontendCallClosedStdoutReportsKnownID(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-front-broken-pipe-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	accepted, release := make(chan struct{}), make(chan struct{})
	var creates atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/workers/w/frontend-tools/calls":
			creates.Add(1)
			_, _ = io.WriteString(w, `{"id":"ft-1"}`)
		case "/v1/workers/w/frontend-tools/calls/ft-1":
			close(accepted)
			<-release
			_, _ = io.WriteString(w, `{"result":{"content":"done","error":""}}`)
		default:
			http.NotFound(w, r)
		}
	})}
	go server.Serve(l)
	t.Cleanup(func() { server.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestFrontendCallCLIChild$")
	cmd.Env = append(os.Environ(), "AC_FRONTEND_CALL_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID=w", "AGENT_COMMANDER_TOKEN=token")
	cmd.Stdin = strings.NewReader(`{"name":"x","arguments":{}}`)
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
		t.Fatal("call not accepted")
	}
	if err := stdout.Close(); err != nil {
		t.Fatal(err)
	}
	close(release)
	err = cmd.Wait()
	if err == nil || ctx.Err() != nil || !strings.Contains(stderr.String(), "frontend call ft-1") || !strings.Contains(stderr.String(), "app action may have occurred") || creates.Load() != 1 {
		t.Fatalf("closed stdout: stderr=%q err=%v creates=%d", stderr.String(), err, creates.Load())
	}
}

func TestFrontendCallSignalCancelsOpenStdin(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "ac-front-signal-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) })}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestFrontendCallCLIChild$")
			cmd.Env = append(os.Environ(), "AC_FRONTEND_CALL_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID=w", "AGENT_COMMANDER_TOKEN=token")
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer stdin.Close()
			var output bytes.Buffer
			cmd.Stdout = &output
			cmd.Stderr = &output
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(stdin, `{`); err != nil {
				t.Fatal(err)
			}
			// Wait until the process is running its read path before signaling.
			time.Sleep(200 * time.Millisecond)
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err == nil || ctx.Err() != nil || !strings.Contains(output.String(), "context canceled") {
				t.Fatalf("signal result %s %v", output.String(), err)
			}
		})
	}
	if requests.Load() != 0 {
		t.Fatalf("cancelled input dispatched %d requests", requests.Load())
	}
}

func TestFrontendCallSignalRetiresAcceptedCall(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		for _, delayed := range []bool{false, true} {
			name := fmt.Sprintf("%s/delayed-create=%t", sig, delayed)
			t.Run(name, func(t *testing.T) {
				dir, err := os.MkdirTemp("/tmp", "ac-front-signal-call-")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.RemoveAll(dir) })
				socket := filepath.Join(dir, "s.sock")
				listener, err := net.Listen("unix", socket)
				if err != nil {
					t.Fatal(err)
				}
				entered, release, polled, retired := make(chan struct{}), make(chan struct{}), make(chan struct{}, 1), make(chan struct{}, 1)
				var creates, cancels atomic.Int32
				server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/v1/workers/w/frontend-tools/calls":
						creates.Add(1)
						close(entered)
						if delayed {
							<-release
						}
						_, _ = io.WriteString(w, `{"id":"ft-1"}`)
					case "/v1/workers/w/frontend-tools/calls/ft-1":
						select {
						case polled <- struct{}{}:
						default:
						}
						_, _ = io.WriteString(w, `{"id":"ft-1","result":null}`)
					case "/v1/workers/w/frontend-tools/calls/ft-1/cancel":
						cancels.Add(1)
						retired <- struct{}{}
						_, _ = io.WriteString(w, `{}`)
					default:
						http.NotFound(w, r)
					}
				})}
				go server.Serve(listener)
				t.Cleanup(func() { server.Close() })
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, exe, "-test.run=^TestFrontendCallCLIChild$")
				cmd.Env = append(os.Environ(), "AC_FRONTEND_CALL_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID=w", "AGENT_COMMANDER_TOKEN=token")
				cmd.Stdin = strings.NewReader(`{"name":"x","arguments":{}}`)
				var output bytes.Buffer
				cmd.Stdout = &output
				cmd.Stderr = &output
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal("create not received")
				}
				if !delayed {
					select {
					case <-polled:
					case <-ctx.Done():
						t.Fatal("accepted call not polled")
					}
				}
				if err := cmd.Process.Signal(sig); err != nil {
					t.Fatal(err)
				}
				if delayed {
					close(release)
				}
				done := make(chan error, 1)
				go func() { done <- cmd.Wait() }()
				select {
				case err := <-done:
					if err == nil || (!strings.Contains(output.String(), "context canceled") && !strings.Contains(output.String(), sig.String()+" signal received")) {
						t.Fatalf("result %s %v", output.String(), err)
					}
				case <-ctx.Done():
					t.Fatal("signal did not stop call")
				}
				select {
				case <-retired:
				case <-ctx.Done():
					t.Fatal("accepted call was not retired")
				}
				if creates.Load() != 1 || cancels.Load() != 1 {
					t.Fatalf("creates=%d cancels=%d", creates.Load(), cancels.Load())
				}
			})
		}
	}
}
