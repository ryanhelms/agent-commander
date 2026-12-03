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

func TestListForwardsWorkerPathAndPreservesResultAndError(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-frontend-list-adapter-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	const payload = `[{"name":"example","parameters":{"maximum":9007199254740993}}]`
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/workers/w-1/frontend-tools" || r.Header.Get("Authorization") != "Bearer scoped" {
			t.Errorf("unexpected request %s %s auth=%q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		if r.Header.Get("Content-Type") != "" {
			t.Errorf("unexpected content type %q", r.Header.Get("Content-Type"))
		}
		if calls.Load() == 1 {
			_, _ = io.WriteString(w, payload)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"denied"}`)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := localapi.New(socket, "scoped")
	got, err := List(ctx, c, "/v1/workers/w-1")
	if err != nil || string(got) != payload {
		t.Fatalf("result %s: %v", got, err)
	}
	_, err = List(ctx, c, "/v1/workers/w-1")
	var response *localapi.ResponseError
	if !errors.As(err, &response) || response.StatusCode != http.StatusForbidden || !strings.Contains(err.Error(), "denied") || calls.Load() != 2 {
		t.Fatalf("error %v calls %d", err, calls.Load())
	}
}
