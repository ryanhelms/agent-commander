package frontendtools

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/localapi"
)

func fixtureClient(t *testing.T, handler http.HandlerFunc) *localapi.Client {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ac-front-call-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: handler}
	go s.Serve(listener)
	t.Cleanup(func() { s.Close() })
	return localapi.New(socket, "fixture")
}

func TestCallPreservesInputAndAppResult(t *testing.T) {
	var creates, polls atomic.Int32
	const input = `{"name":"picker","arguments":{"number":9007199254740993}}`
	c := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			http.Error(w, "denied", 403)
			return
		}
		switch r.URL.Path {
		case "/v1/workers/w/frontend-tools/calls":
			creates.Add(1)
			body, _ := io.ReadAll(r.Body)
			if string(body) != input {
				t.Errorf("body %s", body)
			}
			_, _ = io.WriteString(w, `{"id":"ft-1"}`)
		case "/v1/workers/w/frontend-tools/calls/ft-1":
			polls.Add(1)
			_, _ = io.WriteString(w, `{"id":"ft-1","result":{"content":"partial","error":"app refused"}}`)
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	got, err := Call(t.Context(), c, "/v1/workers/w", []byte(input))
	if err != nil || got != (Result{Content: "partial", Error: "app refused", CallID: "ft-1"}) || creates.Load() != 1 || polls.Load() != 1 {
		t.Fatalf("result %+v %v creates=%d polls=%d", got, err, creates.Load(), polls.Load())
	}
}

func TestCallDoesNotRetryUncertainCreateOrPoll(t *testing.T) {
	for _, phase := range []string{"create", "poll"} {
		t.Run(phase, func(t *testing.T) {
			var creates, polls, cancels atomic.Int32
			c := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/workers/w/frontend-tools/calls":
					creates.Add(1)
					if phase == "create" {
						conn, _, err := w.(http.Hijacker).Hijack()
						if err != nil {
							t.Error(err)
							return
						}
						conn.Close()
						return
					}
					_, _ = io.WriteString(w, `{"id":"ft-1"}`)
				case "/v1/workers/w/frontend-tools/calls/ft-1":
					polls.Add(1)
					http.Error(w, "unavailable", 503)
				case "/v1/workers/w/frontend-tools/calls/ft-1/cancel":
					cancels.Add(1)
					_, _ = io.WriteString(w, `{}`)
				default:
					http.NotFound(w, r)
				}
			})
			_, err := Call(t.Context(), c, "/v1/workers/w", []byte(`{"name":"x","arguments":{}}`))
			want := "frontend call delivery is unconfirmed"
			if phase == "poll" {
				want = "frontend call ft-1 result delivery is unconfirmed"
			}
			if err == nil || !strings.Contains(err.Error(), want) || creates.Load() != 1 || cancels.Load() != 0 || (phase == "poll" && polls.Load() != 1) {
				t.Fatalf("%s: %v creates=%d polls=%d cancels=%d", phase, err, creates.Load(), polls.Load(), cancels.Load())
			}
		})
	}
}

func TestCallCancellationCausesAndDelayedCreate(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cause      error
		wantCancel bool
	}{
		{"explicit", context.Canceled, true}, {"peer loss", errors.New("peer disconnected"), false}, {"deadline", context.DeadlineExceeded, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var cancels atomic.Int32
			c := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/workers/w/frontend-tools/calls":
					close(entered)
					<-release
					_, _ = io.WriteString(w, `{"id":"ft-1"}`)
				case "/v1/workers/w/frontend-tools/calls/ft-1/cancel":
					cancels.Add(1)
					_, _ = io.WriteString(w, `{}`)
				default:
					http.NotFound(w, r)
				}
			})
			ctx, stop := context.WithCancelCause(t.Context())
			defer stop(nil)
			done := make(chan error, 1)
			go func() { _, err := Call(ctx, c, "/v1/workers/w", []byte(`{"name":"x","arguments":{}}`)); done <- err }()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("create not received")
			}
			stop(tc.cause)
			close(release)
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("cancel returned success")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("call did not return")
			}
			if (cancels.Load() == 1) != tc.wantCancel {
				t.Fatalf("cancels=%d", cancels.Load())
			}
		})
	}
}

func TestCallAlreadyCancelledDoesNotDispatch(t *testing.T) {
	var calls atomic.Int32
	c := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1) })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Call(ctx, c, "/v1/workers/w", []byte(`{}`)); !errors.Is(err, context.Canceled) || calls.Load() != 0 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}

func TestCallFromCLIRetiresCancellationWithDistinctCause(t *testing.T) {
	for _, cli := range []bool{false, true} {
		t.Run(map[bool]string{false: "mcp", true: "cli"}[cli], func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var cancels atomic.Int32
			c := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/workers/w/frontend-tools/calls":
					close(entered)
					<-release
					_, _ = io.WriteString(w, `{"id":"ft-1"}`)
				case "/v1/workers/w/frontend-tools/calls/ft-1/cancel":
					cancels.Add(1)
					_, _ = io.WriteString(w, `{}`)
				default:
					http.NotFound(w, r)
				}
			})
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			done := make(chan error, 1)
			go func() {
				call := Call
				if cli {
					call = CallFromCLI
				}
				_, err := call(ctx, c, "/v1/workers/w", []byte(`{"name":"x","arguments":{}}`))
				done <- err
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("create not received")
			}
			// Go 1.26.0 signal causes do not match context.Canceled via errors.Is.
			cancel(errors.New("signal received"))
			close(release)
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("call returned %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("call did not return")
			}
			if (cancels.Load() == 1) != cli {
				t.Fatalf("cancels=%d, cli=%t", cancels.Load(), cli)
			}
		})
	}
}

func TestCallFromCLIDeadlineDoesNotRetire(t *testing.T) {
	polled := make(chan struct{}, 1)
	var cancels atomic.Int32
	c := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/workers/w/frontend-tools/calls":
			_, _ = io.WriteString(w, `{"id":"ft-1"}`)
		case "/v1/workers/w/frontend-tools/calls/ft-1":
			select {
			case polled <- struct{}{}:
			default:
			}
			_, _ = io.WriteString(w, `{"id":"ft-1","result":null}`)
		case "/v1/workers/w/frontend-tools/calls/ft-1/cancel":
			cancels.Add(1)
			_, _ = io.WriteString(w, `{}`)
		default:
			http.NotFound(w, r)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_, err := CallFromCLI(ctx, c, "/v1/workers/w", []byte(`{"name":"x","arguments":{}}`))
	if !errors.Is(err, context.DeadlineExceeded) || cancels.Load() != 0 || len(polled) != 1 {
		t.Fatalf("err=%v cancels=%d polled=%d", err, cancels.Load(), len(polled))
	}
}

func TestCallWaitDeadlineAndPostIDCancellation(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(map[bool]string{false: "deadline", true: "cancellation"}[explicit], func(t *testing.T) {
			polled := make(chan struct{}, 1)
			var creates, cancels atomic.Int32
			c := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/workers/w/frontend-tools/calls":
					creates.Add(1)
					_, _ = io.WriteString(w, `{"id":"ft-1"}`)
				case "/v1/workers/w/frontend-tools/calls/ft-1":
					polled <- struct{}{}
					_, _ = io.WriteString(w, `{"id":"ft-1","result":null}`)
				case "/v1/workers/w/frontend-tools/calls/ft-1/cancel":
					cancels.Add(1)
					_, _ = io.WriteString(w, `{}`)
				default:
					http.NotFound(w, r)
				}
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if !explicit {
				var deadlineCancel context.CancelFunc
				ctx, deadlineCancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer deadlineCancel()
			}
			done := make(chan error, 1)
			go func() { _, err := Call(ctx, c, "/v1/workers/w", []byte(`{"name":"x","arguments":{}}`)); done <- err }()
			if explicit {
				select {
				case <-polled:
					cancel()
				case <-time.After(2 * time.Second):
					t.Fatal("poll not received")
				}
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("wait returned success")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("wait did not stop")
			}
			if creates.Load() != 1 || (cancels.Load() == 1) != explicit {
				t.Fatalf("creates=%d cancels=%d", creates.Load(), cancels.Load())
			}
		})
	}
}

func TestCallCreateDeadlineRemainsUncertain(t *testing.T) {
	var creates, cancels atomic.Int32
	c := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			cancels.Add(1)
			_, _ = io.WriteString(w, `{}`)
			return
		}
		creates.Add(1)
		<-r.Context().Done()
	})
	start := time.Now()
	_, err := Call(t.Context(), c, "/v1/workers/w", []byte(`{"name":"x","arguments":{}}`))
	if err == nil || !strings.Contains(err.Error(), "delivery is unconfirmed") || creates.Load() != 1 || cancels.Load() != 0 || time.Since(start) < 2500*time.Millisecond || time.Since(start) > 5*time.Second {
		t.Fatalf("create timeout: %v creates=%d cancels=%d elapsed=%s", err, creates.Load(), cancels.Load(), time.Since(start))
	}
}
