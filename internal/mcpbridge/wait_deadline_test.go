package mcpbridge

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func waitTestClient(t *testing.T, persistent bool, question http.HandlerFunc) *mcp.ClientSession {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ac-wait-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "service.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/workers/worker/frontend-tools/ready" {
			_, _ = fmt.Fprint(w, `{}`)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/v1/workers/worker/questions/question" || r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		question(w, r)
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	env := map[string]string{
		"AGENT_COMMANDER_WORKER_ID": "worker", "AGENT_COMMANDER_RUN_ID": "run",
		"AGENT_COMMANDER_TOKEN": "fixture-token", "AGENT_COMMANDER_ROLE": "worker",
		"COMMANDER_NETWORK_SOCKET": os.DevNull,
	}
	if persistent {
		env["AGENT_COMMANDER_PERSISTENT_SSH_WAIT"] = "1"
	}
	bridge, err := buildServer(t.Context(), localapi.New(socket, "fixture-token"), env, nil)
	if err != nil {
		t.Fatal(err)
	}
	serverSide, clientSide := mcp.NewInMemoryTransports()
	serverSession, err := bridge.Connect(t.Context(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client, err := mcp.NewClient(&mcp.Implementation{Name: "wait-test", Version: "1"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func callWait(ctx context.Context, client *mcp.ClientSession) (*mcp.CallToolResult, error) {
	return client.CallTool(ctx, &mcp.CallToolParams{Name: "commander_wait", Arguments: map[string]any{"request_id": "question", "timeout_seconds": 1}})
}

func waitResultText(result *mcp.CallToolResult) string {
	if result == nil {
		return ""
	}
	var text strings.Builder
	for _, content := range result.Content {
		if c, ok := content.(*mcp.TextContent); ok {
			text.WriteString(c.Text)
		}
	}
	return text.String()
}

func TestCommanderWaitDeadlineCancelsSlowServiceCall(t *testing.T) {
	for _, tc := range []struct {
		name         string
		firstPending bool
		persistent   bool
	}{
		{"without authorized response", false, false},
		{"after authorized pending response", true, false},
		{"persistent without authorized response", false, true},
		{"persistent after authorized pending response", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var requests atomic.Int32
			cancelled := make(chan struct{}, 1)
			client := waitTestClient(t, tc.persistent, func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) == 1 && tc.firstPending {
					_, _ = fmt.Fprint(w, `{"id":"question","status":"pending","question":"continue?"}`)
					return
				}
				<-r.Context().Done()
				cancelled <- struct{}{}
			})
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			start := time.Now()
			result, err := callWait(ctx, client)
			elapsed := time.Since(start)
			if err != nil || result == nil || elapsed > 2200*time.Millisecond {
				t.Fatalf("wait exceeded deadline or failed: %v, %+v, elapsed %s", err, result, elapsed)
			}
			text := waitResultText(result)
			if tc.firstPending {
				if result.IsError || !strings.Contains(text, `"status":"pending"`) || !strings.Contains(text, `"question":"continue?"`) {
					t.Fatalf("last authorized pending response not preserved: %+v %q", result, text)
				}
			} else if !result.IsError || !strings.Contains(text, "deadline exceeded") {
				t.Fatalf("missing first response did not return timeout: %+v %q", result, text)
			}
			select {
			case <-cancelled:
			case <-time.After(time.Second):
				t.Fatal("service request did not observe cancellation")
			}
			want := int32(1)
			if tc.firstPending {
				want = 2
			}
			if got := requests.Load(); got != want {
				t.Fatalf("received %d requests, want %d", got, want)
			}
		})
	}
}

func TestCommanderWaitCallerCancellationOverridesPending(t *testing.T) {
	var requests atomic.Int32
	started := make(chan struct{})
	cancelled := make(chan struct{})
	client := waitTestClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			_, _ = fmt.Fprint(w, `{"id":"question","status":"pending"}`)
			return
		}
		close(started)
		<-r.Context().Done()
		close(cancelled)
	})
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() {
		result, err := callWait(ctx, client)
		if err == nil && result != nil && !result.IsError {
			done <- fmt.Errorf("cancellation returned a successful result: %s", waitResultText(result))
			return
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			done <- err
			return
		}
		if err == nil && (result == nil || !strings.Contains(waitResultText(result), "context canceled")) {
			done <- fmt.Errorf("unexpected cancellation error result: %+v", result)
			return
		}
		done <- nil
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("second service request did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("caller cancellation did not return")
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("caller cancellation did not stop the service request")
	}
}

func TestCommanderWaitPersistentOutageKeepsOnlyObservedPending(t *testing.T) {
	for _, firstPending := range []bool{false, true} {
		t.Run(fmt.Sprintf("pending=%v", firstPending), func(t *testing.T) {
			t.Parallel()
			var requests atomic.Int32
			client := waitTestClient(t, true, func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) == 1 && firstPending {
					_, _ = fmt.Fprint(w, `{"status":"pending"}`)
					return
				}
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				_ = conn.Close()
			})
			start := time.Now()
			result, err := callWait(t.Context(), client)
			if err != nil || result == nil || time.Since(start) > 2200*time.Millisecond {
				t.Fatalf("persistent wait failed or exceeded deadline: %+v, %v", result, err)
			}
			text := waitResultText(result)
			if firstPending && (result.IsError || !strings.Contains(text, `"status":"pending"`)) {
				t.Fatalf("persistent wait lost its observed pending state: %+v %q", result, text)
			}
			if !firstPending && (!result.IsError || !strings.Contains(text, "deadline exceeded")) {
				t.Fatalf("persistent wait fabricated a result: %+v %q", result, text)
			}
			count := requests.Load()
			if count < 2 {
				t.Fatalf("persistent wait did not retry transport failure: %d", count)
			}
			time.Sleep(100 * time.Millisecond)
			if after := requests.Load(); after != count {
				t.Fatalf("request started after wait returned: %d -> %d", count, after)
			}
		})
	}
}

func TestCommanderWaitPreservesNormalResultsAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name       string
		persistent bool
		mode       string
		want       string
		wantError  bool
		calls      int32
	}{
		{"answered after pending", false, "pending", `"status":"answered"`, false, 2},
		{"terminal cancellation", false, "cancelled", `"status":"cancelled"`, false, 1},
		{"service refusal", false, "refused", "403", true, 1},
		{"persistent service refusal", true, "refused", "403", true, 1},
		{"invalid status", false, "invalid", "unmarshal", true, 1},
		{"persistent transport recovery", true, "disconnect", `"status":"answered"`, false, 3},
		{"nonpersistent transport failure", false, "disconnect", "EOF", true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var requests atomic.Int32
			client := waitTestClient(t, tc.persistent, func(w http.ResponseWriter, r *http.Request) {
				n := requests.Add(1)
				switch {
				case tc.mode == "pending" && n == 1:
					_, _ = fmt.Fprint(w, `{"status":"pending"}`)
				case tc.mode == "cancelled":
					_, _ = fmt.Fprint(w, `{"status":"cancelled"}`)
				case tc.mode == "refused":
					w.WriteHeader(http.StatusForbidden)
					_, _ = fmt.Fprint(w, `{"error":"denied"}`)
				case tc.mode == "invalid":
					_, _ = fmt.Fprint(w, `{"status":3}`)
				case tc.mode == "disconnect" && n <= 2:
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					_ = conn.Close()
				default:
					_, _ = fmt.Fprint(w, `{"status":"answered"}`)
				}
			})
			result, err := callWait(t.Context(), client)
			if err != nil || result == nil || result.IsError != tc.wantError || !strings.Contains(waitResultText(result), tc.want) || requests.Load() != tc.calls {
				t.Fatalf("result %+v %q, err %v, requests %d", result, waitResultText(result), err, requests.Load())
			}
		})
	}
}
