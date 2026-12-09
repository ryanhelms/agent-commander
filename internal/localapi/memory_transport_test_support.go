//go:build commander_inmemory_test

package localapi

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
)

// NewMemoryClientForTest retains the real Client, HTTP transport, request
// serialization and DoOnce behavior. Only the dialer is replaced, and only
// in explicitly tagged test builds; neither endpoint is an OS socket.
func NewMemoryClientForTest(handler http.Handler, token string) *Client {
	client := New("unused-in-memory-only", token)
	transport := client.http.Transport.(*http.Transport)
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		caller, server := net.Pipe()
		go func() {
			defer server.Close()
			request, err := http.ReadRequest(bufio.NewReader(server))
			if err != nil {
				return
			}
			defer request.Body.Close()
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			response := recorder.Result()
			defer response.Body.Close()
			_ = response.Write(server)
		}()
		return caller, nil
	}
	return client
}
