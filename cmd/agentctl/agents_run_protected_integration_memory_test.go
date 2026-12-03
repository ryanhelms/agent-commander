//go:build commander_inmemory_test

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"agentcommander/internal/localapi"
)

// Registered CLI binding and the real one-shot client use an in-memory HTTP
// connection. This is not a CLI process, actual service, or authority test.
func TestRunProtectedCLIDispatchMemory(t *testing.T) {
	cmd, ok := findCommand("run-protected")
	if !ok {
		t.Fatal("command missing")
	}
	call, err := cmd.call([]string{"run-protected", "--idempotency-key=a,b", "../é<&", "task", "<&"})
	if err != nil {
		t.Fatal(err)
	}
	prepared := call.input.(localapi.PreparedJSON)
	wantBody, err := prepared.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var paths []string
	var invalid string
	status, reply := http.StatusServiceUnavailable, ""
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		if readErr != nil || !bytes.Equal(body, wantBody) || len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Idempotency-Key")) != 0 {
			invalid = "request bytes or headers differ"
		}
		code, text := status, reply
		mu.Unlock()
		w.Header().Set("Location", "/v1/runs")
		w.WriteHeader(code)
		_, _ = fmt.Fprint(w, text)
	})
	owner := localapi.NewMemoryClientForTest(handler, "")
	worker := localapi.NewMemoryClientForTest(handler, "worker-token")
	if _, err := executeAPICall(context.Background(), worker, call); err == nil || !strings.Contains(err.Error(), "no request sent") {
		t.Fatalf("worker token not refused: %v", err)
	}
	mu.Lock()
	initial := len(paths)
	mu.Unlock()
	if initial != 0 {
		t.Fatal("token-bearing request dispatched")
	}
	for i, tc := range []struct {
		code          int
		body, visible string
	}{
		{503, "{\"error\":\"protected execution is unavailable\"}\n", "protected execution is unavailable"},
		{503, `{"error":"sensitive-near-match"}`, "HTTP 503"},
		{404, "sensitive old router", "HTTP 404"},
		{307, "sensitive redirect", "HTTP 307"},
		{400, "sensitive invalid", "HTTP 400"},
		{500, "sensitive failure", "HTTP 500"},
		{200, `{"id":"sensitive"}`, "unexpected protected run response"},
		{201, `{}`, "unexpected protected run response"},
		{204, "", "invalid JSON response"},
	} {
		mu.Lock()
		status, reply = tc.code, tc.body
		mu.Unlock()
		result, err := executeAPICall(context.Background(), owner, call)
		if result != nil || err == nil || !strings.Contains(err.Error(), "outcome is unknown") || !strings.Contains(err.Error(), "reconcile before retrying") || !strings.Contains(err.Error(), tc.visible) || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("case %d: result=%q err=%v", i, result, err)
		}
		if tc.code < 200 || tc.code >= 300 {
			var response *localapi.ResponseError
			if !errors.As(err, &response) || response.StatusCode != tc.code {
				t.Fatalf("case %d lost status: %v", i, err)
			}
		}
		mu.Lock()
		count, bad := len(paths), invalid
		var last string
		if count > 0 {
			last = paths[count-1]
		}
		mu.Unlock()
		if count != i+1 || last != "POST /v1/protected-runs" || bad != "" {
			t.Fatalf("case %d paths=%v bad=%s", i, paths, bad)
		}
	}
}
