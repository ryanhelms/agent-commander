package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProtectedDelegateCLIRejectsUnexpectedSuccessWithClosedOutput(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-protected-output-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/runs/run/delegations-v2" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"id":"fixture-receipt"}`))
	})}
	go server.Serve(listener)
	t.Cleanup(func() { _ = server.Close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal([]string{"delegate-protected", "--idempotency-key=k", "run", "parent", "name", "task"})
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestDelegateCLIProcess$")
	cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_DELEGATE_CHILD=1", "AGENT_COMMANDER_TEST_DELEGATE_ARGS="+string(args), "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket)
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = read.Close()
	defer write.Close()
	cmd.Stdout = write
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil || !strings.Contains(stderr.String(), "unexpected protected delegation response") || !strings.Contains(stderr.String(), "outcome is unknown") || !strings.Contains(stderr.String(), "reconcile before retrying") || strings.Contains(stderr.String(), "fixture-receipt") || strings.Contains(stderr.String(), "response could not be written") {
		t.Fatalf("unexpected success with closed stdout: %v %s", err, stderr.String())
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("sent %d requests", got)
	}
}

func TestProtectedDelegateCLITransport(t *testing.T) {
	for _, mode := range []string{"redirect", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			dir, err := os.MkdirTemp("/tmp", "ac-protected-cli-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			socket := filepath.Join(dir, "s.sock")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			var requests atomic.Int32
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Path != "/v1/runs/run/delegations-v2" || r.Header.Get("Idempotency-Key") != "" {
					t.Errorf("unexpected request %s", r.URL.Path)
				}
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["idempotency_key"] != "a,b" {
					t.Errorf("body=%v err=%v", body, err)
				}
				if mode == "redirect" {
					http.Redirect(w, r, "/v1/runs/run/workers", http.StatusTemporaryRedirect)
					return
				}
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				_ = conn.Close()
			})}
			go server.Serve(listener)
			t.Cleanup(func() { _ = server.Close() })
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			args, _ := json.Marshal([]string{"delegate-protected", "--idempotency-key=a,b", "run", "parent", "name", "task"})
			cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestDelegateCLIProcess$")
			cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_DELEGATE_CHILD=1", "AGENT_COMMANDER_TEST_DELEGATE_ARGS="+string(args), "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_TOKEN=token")
			out, err := cmd.CombinedOutput()
			if err == nil || (mode == "redirect" && !strings.Contains(string(out), "307")) || (mode == "disconnect" && !strings.Contains(string(out), "outcome is unknown")) {
				t.Fatalf("%s: %v %s", mode, err, out)
			}
			if got := requests.Load(); got != 1 {
				t.Fatalf("sent %d requests", got)
			}
		})
	}
}
