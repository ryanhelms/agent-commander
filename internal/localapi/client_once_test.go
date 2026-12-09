package localapi

import (
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDoOnceRedirectAndDisconnect(t *testing.T) {
	for _, mode := range []string{"redirect", "server-error", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			dir, err := os.MkdirTemp("/tmp", "ac-once-")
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
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if mode == "redirect" {
					http.Redirect(w, r, "/v1/legacy", http.StatusTemporaryRedirect)
					return
				}
				if mode == "server-error" {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`{"error":"unavailable"}`))
					return
				}
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				conn.Close()
			})}
			go server.Serve(listener)
			t.Cleanup(func() { server.Close() })
			_, err = New(socket, "token").DoOnce(t.Context(), "POST", "/v1/protected", map[string]string{"idempotency_key": "k"})
			if mode == "redirect" || mode == "server-error" {
				var response *ResponseError
				want := 307
				if mode == "server-error" {
					want = 503
				}
				if !errors.As(err, &response) || response.StatusCode != want || !strings.Contains(err.Error(), "outcome is unknown") {
					t.Fatalf("redirect: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "outcome is unknown") {
				t.Fatalf("disconnect: %v", err)
			}
			if got := requests.Load(); got != 1 {
				t.Fatalf("requests=%d", got)
			}
		})
	}
}
