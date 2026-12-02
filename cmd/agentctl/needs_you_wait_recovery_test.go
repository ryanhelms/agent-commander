package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWaitCLITransportAndCancellation(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1 for Unix socket and subprocess integration")
	}
	for _, tc := range []struct {
		name       string
		mode       string
		want       string
		wantError  bool
		persistent bool
	}{
		{"outage after pending", "pending", `"status": "pending"`, false, true},
		{"outage before observation", "outage", "deadline exceeded", true, true},
		{"transport recovery", "recovery", `"status": "answered"`, false, true},
		{"nonpersistent outage", "outage", "EOF", true, false},
		{"authorization refusal", "denied", "(403)", true, true},
		{"caller cancellation", "cancel", "context canceled", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			dir, err := os.MkdirTemp("/tmp", "ac-wait-recovery-")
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
			started := make(chan struct{}, 1)
			cancelled := make(chan struct{}, 1)
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/v1/workers/w/questions/q" || r.Header.Get("Authorization") != "Bearer token" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				n := requests.Add(1)
				switch {
				case tc.mode == "pending" && n == 1:
					_, _ = fmt.Fprint(w, `{"id":"q","status":"pending"}`)
				case tc.mode == "cancel" && n == 1:
					_, _ = fmt.Fprint(w, `{"id":"q","status":"pending"}`)
				case tc.mode == "cancel":
					started <- struct{}{}
					<-r.Context().Done()
					cancelled <- struct{}{}
				case tc.mode == "recovery" && n >= 3:
					_, _ = fmt.Fprint(w, `{"id":"q","status":"answered","answer":"ready"}`)
				case tc.mode == "denied":
					w.WriteHeader(http.StatusForbidden)
					_, _ = fmt.Fprint(w, `{"error":"denied"}`)
				default:
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					_ = conn.Close()
				}
			})}
			go server.Serve(listener)
			t.Cleanup(func() { server.Close() })
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			args, _ := json.Marshal([]string{"wait", "--timeout-seconds", "1", "q"})
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWaitSubprocess$")
			persistent := "0"
			if tc.persistent {
				persistent = "1"
			}
			cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_WAIT_CHILD=1", "AGENT_COMMANDER_TEST_WAIT_ARGS="+string(args),
				"AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID=w", "AGENT_COMMANDER_TOKEN=token", "AGENT_COMMANDER_PERSISTENT_SSH_WAIT="+persistent)
			if tc.mode == "cancel" {
				out := new(strings.Builder)
				cmd.Stdout, cmd.Stderr = out, out
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				select {
				case <-started:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				if err := cmd.Process.Signal(os.Interrupt); err != nil {
					t.Fatal(err)
				}
				err := cmd.Wait()
				if err == nil || !strings.Contains(out.String(), tc.want) {
					t.Fatalf("caller cancellation result: %s (%v)", out.String(), err)
				}
				select {
				case <-cancelled:
				case <-ctx.Done():
					t.Fatal("service read did not observe cancellation")
				}
				return
			}
			out, err := cmd.CombinedOutput()
			if (err != nil) != tc.wantError || !strings.Contains(string(out), tc.want) {
				t.Fatalf("%s returned %s (%v)", tc.mode, out, err)
			}
			if tc.mode == "denied" && requests.Load() != 1 {
				t.Fatalf("authorization refusal was retried: %d calls", requests.Load())
			}
			if tc.persistent && tc.mode != "denied" && requests.Load() < 2 {
				t.Fatalf("persistent wait did not retry the transport failure: %d calls", requests.Load())
			}
		})
	}
}
