package localapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// memoryConn never opens a socket; the transport reads a scripted HTTP reply.
type memoryConn struct {
	reader  io.Reader
	ready   chan struct{}
	once    sync.Once
	onWrite func([]byte)
}

func newMemoryConn(reader io.Reader) *memoryConn {
	return &memoryConn{reader: reader, ready: make(chan struct{})}
}

func (c *memoryConn) Read(p []byte) (int, error) { <-c.ready; return c.reader.Read(p) }
func (c *memoryConn) Write(p []byte) (int, error) {
	c.once.Do(func() {
		if c.onWrite != nil {
			c.onWrite(p)
		}
		close(c.ready)
	})
	return len(p), nil
}
func (*memoryConn) Close() error                     { return nil }
func (*memoryConn) LocalAddr() net.Addr              { return nil }
func (*memoryConn) RemoteAddr() net.Addr             { return nil }
func (*memoryConn) SetDeadline(time.Time) error      { return nil }
func (*memoryConn) SetReadDeadline(time.Time) error  { return nil }
func (*memoryConn) SetWriteDeadline(time.Time) error { return nil }

type failingMemoryReader struct{ err error }

func (r failingMemoryReader) Read([]byte) (int, error) { return 0, r.err }

type cancelingMemoryReader struct {
	cancel context.CancelCauseFunc
	cause  error
	err    error
}

func (r cancelingMemoryReader) Read([]byte) (int, error) {
	r.cancel(r.cause)
	return 0, r.err
}

type memoryRoundTripper func(*http.Request) (*http.Response, error)

func (f memoryRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type markerReturningMarshaler struct{ cause error }

func (m markerReturningMarshaler) MarshalJSON() ([]byte, error) {
	return nil, &onceBadSuccess{cause: m.cause}
}

type finalErrorMemoryReader struct {
	reader *strings.Reader
	err    error
}

func (r *finalErrorMemoryReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 && r.reader.Len() == 0 {
		return n, r.err
	}
	return n, err
}

func TestDoOnceClientGuardMemory(t *testing.T) {
	var nilTransport *http.Transport
	cases := []struct {
		name   string
		client *Client
		want   string
	}{
		{"nil client", nil, "uninitialized local API client"},
		{"zero client", &Client{}, "uninitialized local API client"},
		{"nil transport", &Client{http: &http.Client{}}, "unsupported local API transport"},
		{"typed nil transport", &Client{http: &http.Client{Transport: nilTransport}}, "unsupported local API transport"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := tc.client.DoOnce(context.Background(), http.MethodPost, "/bad", nil)
			if result != nil || err == nil || err.Error() != "expected a /v1/ API path" {
				t.Fatalf("invalid path: result = %q, error = %v", result, err)
			}
			result, err = tc.client.DoOnce(context.Background(), http.MethodPost, "/v1/protected", nil)
			if result != nil || err == nil || err.Error() != tc.want {
				t.Fatalf("uninitialized client: result = %q, error = %v, want %q", result, err, tc.want)
			}
			result, err = tc.client.DoOnce(nil, http.MethodPost, "/v1/protected", nil)
			if result != nil || err == nil || err.Error() != tc.want {
				t.Fatalf("uninitialized client with nil context: result = %q, error = %v, want %q", result, err, tc.want)
			}
		})
	}

	t.Run("context preflight", func(t *testing.T) {
		var attempts atomic.Int32
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			return nil, errors.New("unexpected dial")
		}}
		client := &Client{http: &http.Client{Transport: transport}}
		result, err := client.DoOnce(nil, http.MethodPost, "/bad", nil)
		if result != nil || err == nil || err.Error() != "expected a /v1/ API path" {
			t.Fatalf("invalid path with nil context: %q, %v", result, err)
		}
		result, err = client.DoOnce(nil, http.MethodPost, "/v1/protected", nil)
		if result != nil || err == nil || err.Error() != "local API context is required" || strings.Contains(err.Error(), "unknown") {
			t.Fatalf("nil context: %q, %v", result, err)
		}
		cancelCause := errors.New("owner canceled")
		canceled, cancel := context.WithCancelCause(context.Background())
		cancel(cancelCause)
		deadlineCause := errors.New("deadline reached")
		deadline, stopDeadline := context.WithDeadlineCause(context.Background(), time.Unix(0, 0), deadlineCause)
		defer stopDeadline()
		for _, tc := range []struct {
			ctx   context.Context
			want  error
			cause error
		}{{canceled, context.Canceled, cancelCause}, {deadline, context.DeadlineExceeded, deadlineCause}} {
			result, err = client.DoOnce(tc.ctx, http.MethodPost, "/v1/protected", nil)
			if result != nil || !errors.Is(err, tc.want) || !errors.Is(err, tc.cause) || strings.Contains(err.Error(), "unknown") || strings.Contains(err.Error(), tc.cause.Error()) {
				t.Fatalf("canceled context: %q, %v", result, err)
			}
		}
		if got := attempts.Load(); got != 0 {
			t.Fatalf("preflight dial attempts = %d, want 0", got)
		}
	})

	t.Run("cancellation after preflight remains uncertain", func(t *testing.T) {
		var attempts atomic.Int32
		cause := errors.New("sensitive custom cancellation")
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			cancel(cause)
			return nil, context.Canceled
		}}
		client := &Client{http: &http.Client{Transport: transport}}
		result, err := client.DoOnce(ctx, http.MethodPost, "/v1/protected", nil)
		if result != nil || !errors.Is(err, context.Canceled) || !errors.Is(err, cause) || !strings.Contains(err.Error(), "outcome is unknown") || !strings.Contains(err.Error(), "reconcile before retrying") || strings.Contains(err.Error(), "sensitive") || attempts.Load() != 1 {
			t.Fatalf("after preflight: result = %q, error = %v, attempts = %d", result, err, attempts.Load())
		}
	})

	t.Run("independent observed transport error is retained", func(t *testing.T) {
		var attempts atomic.Int32
		cause := errors.New("sensitive cancellation cause")
		failure := errors.New("sensitive independent transport failure")
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		httpClient := &http.Client{Transport: memoryRoundTripper(func(*http.Request) (*http.Response, error) {
			attempts.Add(1)
			cancel(cause)
			return nil, failure
		})}
		result, err := (&Client{}).exchangeWithLimit(httpClient, ctx, http.MethodPost, "/v1/protected", nil, nil, 4<<20)
		if result != nil || !errors.Is(err, failure) || !errors.Is(err, context.Canceled) || !errors.Is(err, cause) || strings.Contains(err.Error(), "sensitive") || attempts.Load() != 1 {
			t.Fatalf("independent failure: result = %q, error = %v, attempts = %d", result, err, attempts.Load())
		}
		if _, ok := err.(*onceTransportError); !ok {
			t.Fatalf("unexpected error marker: %T", err)
		}
	})

	t.Run("initialized transport attempts once", func(t *testing.T) {
		var attempts atomic.Int32
		failure := errors.New("sensitive dial failure")
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			return nil, failure
		}}
		client := &Client{http: &http.Client{Transport: transport}}
		result, err := client.DoOnce(context.Background(), http.MethodPost, "/v1/protected", nil)
		if result != nil || !errors.Is(err, failure) || !strings.Contains(err.Error(), "outcome is unknown") || !strings.Contains(err.Error(), "reconcile before retrying") || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("dispatch error: result = %q, error = %v", result, err)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("dial attempts = %d, want 1", got)
		}
	})

	t.Run("marshaler failure is pre-send despite nested marker", func(t *testing.T) {
		var attempts atomic.Int32
		failure := errors.New("sensitive marshal failure")
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			return nil, errors.New("unexpected dial")
		}}
		client := &Client{http: &http.Client{Transport: transport}}
		result, err := client.DoOnce(context.Background(), http.MethodPost, "/v1/protected", markerReturningMarshaler{cause: failure})
		if result != nil || !errors.Is(err, failure) || err.Error() != "could not prepare Commander API request" || strings.Contains(err.Error(), "unknown") || strings.Contains(err.Error(), "reconcile") || strings.Contains(err.Error(), "sensitive") || attempts.Load() != 0 {
			t.Fatalf("pre-response marker: result = %q, error = %v, attempts = %d", result, err, attempts.Load())
		}
	})

	t.Run("wrapped pre-send marker cannot hide transport uncertainty", func(t *testing.T) {
		var attempts atomic.Int32
		failure := errors.New("sensitive dial failure")
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			return nil, &oncePrepareError{cause: failure}
		}}
		result, err := (&Client{http: &http.Client{Transport: transport}}).DoOnce(context.Background(), http.MethodPost, "/v1/protected", nil)
		if result != nil || !errors.Is(err, failure) || !strings.Contains(err.Error(), "outcome is unknown") || !strings.Contains(err.Error(), "reconcile before retrying") || strings.Contains(err.Error(), "sensitive") || attempts.Load() != 1 {
			t.Fatalf("transport marker: result = %q, error = %v, attempts = %d", result, err, attempts.Load())
		}
	})

	t.Run("malformed method is pre-send", func(t *testing.T) {
		var attempts atomic.Int32
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			return nil, errors.New("unexpected dial")
		}}
		result, err := (&Client{http: &http.Client{Transport: transport}}).DoOnce(context.Background(), "POST\nsensitive", "/v1/protected", nil)
		if result != nil || err == nil || err.Error() != "could not prepare Commander API request" || strings.Contains(err.Error(), "unknown") || strings.Contains(err.Error(), "reconcile") || strings.Contains(err.Error(), "sensitive") || attempts.Load() != 0 {
			t.Fatalf("bad method: result = %q, error = %v, attempts = %d", result, err, attempts.Load())
		}
	})

	t.Run("malformed successful response asks to reconcile", func(t *testing.T) {
		var attempts atomic.Int32
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			return newMemoryConn(strings.NewReader("HTTP/1.1 200 OK\r\nContent-Length: 15\r\nConnection: close\r\n\r\n{sensitive-data")), nil
		}}
		result, err := (&Client{http: &http.Client{Transport: transport}}).DoOnce(context.Background(), http.MethodPost, "/v1/protected", nil)
		if result != nil || err == nil || !strings.Contains(err.Error(), "outcome is unknown") || !strings.Contains(err.Error(), "reconcile before retrying") || strings.Contains(err.Error(), "sensitive-data") || attempts.Load() != 1 {
			t.Fatalf("malformed response: result = %q, error = %v, attempts = %d", result, err, attempts.Load())
		}
	})

	t.Run("normal 503 wording remains unchanged", func(t *testing.T) {
		var attempts atomic.Int32
		body := `{"error":"protected execution is unavailable"}`
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			header := fmt.Sprintf("HTTP/1.1 503 Service Unavailable\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", len(body))
			return newMemoryConn(io.MultiReader(strings.NewReader(header), strings.NewReader(body))), nil
		}}
		refusal := FixedRefusal{StatusCode: http.StatusServiceUnavailable, Body: body, Message: "protected execution is unavailable"}
		result, err := (&Client{http: &http.Client{Transport: transport}}).DoOnceWithRefusal(context.Background(), http.MethodPost, "/v1/protected", nil, refusal)
		var response *ResponseError
		if result != nil || !errors.As(err, &response) || response.StatusCode != http.StatusServiceUnavailable || err.Error() != "request may have been accepted; outcome is unknown, reconcile before retrying: Commander API (503): protected execution is unavailable" || attempts.Load() != 1 {
			t.Fatalf("503 response: result = %q, error = %v, attempts = %d", result, err, attempts.Load())
		}
	})

	t.Run("redirect is not followed", func(t *testing.T) {
		var attempts, redirects atomic.Int32
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			return newMemoryConn(strings.NewReader("HTTP/1.1 307 Temporary Redirect\r\nLocation: /v1/legacy\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")), nil
		}}
		client := &Client{http: &http.Client{Transport: transport, CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			redirects.Add(1)
			if len(via) > 2 {
				return errors.New("too many redirects in fixture")
			}
			return nil
		}}}
		_, err := client.DoOnce(context.Background(), http.MethodPost, "/v1/protected", nil)
		var response *ResponseError
		if !errors.As(err, &response) || response.StatusCode != http.StatusTemporaryRedirect || !strings.Contains(err.Error(), "outcome is unknown") {
			t.Fatalf("redirect error = %v", err)
		}
		if attempts.Load() != 1 || redirects.Load() != 0 {
			t.Fatalf("dial attempts = %d, redirect callbacks = %d", attempts.Load(), redirects.Load())
		}
	})

	t.Run("forces HTTP1 on cloned transport", func(t *testing.T) {
		var attempts atomic.Int32
		var firstWrite atomic.Value
		protocols := new(http.Protocols)
		protocols.SetUnencryptedHTTP2(true)
		transport := &http.Transport{Protocols: protocols, DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			conn := newMemoryConn(strings.NewReader("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}"))
			conn.onWrite = func(p []byte) { firstWrite.Store(string(p)) }
			return conn, nil
		}}
		client := &Client{http: &http.Client{Transport: transport}}
		result, err := client.DoOnce(context.Background(), http.MethodPost, "/v1/protected", nil)
		if err != nil || string(result) != "{}" {
			t.Fatalf("response = %q, error = %v", result, err)
		}
		first, _ := firstWrite.Load().(string)
		if !strings.HasPrefix(first, "POST /v1/protected HTTP/1.1\r\n") || attempts.Load() != 1 {
			t.Fatalf("first request = %q, dial attempts = %d", first, attempts.Load())
		}
		if protocols.HTTP1() || !protocols.UnencryptedHTTP2() {
			t.Fatal("original transport protocols were modified")
		}
	})

	t.Run("oversized response is uncertain", func(t *testing.T) {
		var attempts atomic.Int32
		body := strings.Repeat("x", (4<<20)+1)
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			header := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", len(body))
			return newMemoryConn(io.MultiReader(strings.NewReader(header), strings.NewReader(body))), nil
		}}
		client := &Client{http: &http.Client{Transport: transport}}
		result, err := client.DoOnce(context.Background(), http.MethodPost, "/v1/protected", nil)
		if result != nil || err == nil || !strings.Contains(err.Error(), "response exceeds 4 MiB") || !strings.Contains(err.Error(), "outcome is unknown") || !strings.Contains(err.Error(), "reconcile before retrying") {
			t.Fatalf("oversized response: result = %q, error = %v", result, err)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("dial attempts = %d, want 1", got)
		}
	})

	t.Run("oversized error preserves status", func(t *testing.T) {
		var attempts atomic.Int32
		body := strings.Repeat("sensitive-body", (4<<20)/len("sensitive-body")+1)
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			header := fmt.Sprintf("HTTP/1.1 503 Service Unavailable\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", len(body))
			return newMemoryConn(io.MultiReader(strings.NewReader(header), strings.NewReader(body))), nil
		}}
		client := &Client{http: &http.Client{Transport: transport}}
		result, err := client.DoOnce(context.Background(), http.MethodPost, "/v1/protected", nil)
		var response *ResponseError
		if result != nil || !errors.As(err, &response) || response.StatusCode != http.StatusServiceUnavailable || !errors.Is(err, errOnceResponseTooLarge) || !strings.Contains(err.Error(), "outcome is unknown") || strings.Contains(err.Error(), "sensitive-body") {
			t.Fatalf("oversized response: result = %q, error = %v", result, err)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("dial attempts = %d, want 1", got)
		}
	})

	t.Run("interrupted error preserves status and cause", func(t *testing.T) {
		var attempts atomic.Int32
		failure := errors.New("sensitive-read-error")
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			header := "HTTP/1.1 503 Service Unavailable\r\nContent-Length: 100\r\nConnection: close\r\n\r\nsensitive-body"
			return newMemoryConn(io.MultiReader(strings.NewReader(header), failingMemoryReader{err: failure})), nil
		}}
		client := &Client{http: &http.Client{Transport: transport}}
		result, err := client.DoOnce(context.Background(), http.MethodPost, "/v1/protected", nil)
		var response *ResponseError
		if result != nil || !errors.As(err, &response) || response.StatusCode != http.StatusServiceUnavailable || !errors.Is(err, failure) || !strings.Contains(err.Error(), "outcome is unknown") || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("interrupted response: result = %q, error = %v", result, err)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("dial attempts = %d, want 1", got)
		}
	})

	t.Run("interrupted success sanitizes read error", func(t *testing.T) {
		var attempts atomic.Int32
		failure := errors.New("sensitive-read-error")
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			attempts.Add(1)
			header := "HTTP/1.1 200 OK\r\nContent-Length: 100\r\nConnection: close\r\n\r\nsensitive-body"
			return newMemoryConn(io.MultiReader(strings.NewReader(header), failingMemoryReader{err: failure})), nil
		}}
		result, err := (&Client{http: &http.Client{Transport: transport}}).DoOnce(context.Background(), http.MethodPost, "/v1/protected", nil)
		if result != nil || !errors.Is(err, failure) || !strings.Contains(err.Error(), "outcome is unknown") || !strings.Contains(err.Error(), "reconcile before retrying") || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("interrupted success: result = %q, error = %v", result, err)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("dial attempts = %d, want 1", got)
		}
	})

	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprintf("canceled body read status %d", status), func(t *testing.T) {
			var attempts atomic.Int32
			cause := errors.New("sensitive cancellation cause")
			failure := errors.New("sensitive independent read failure")
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
				attempts.Add(1)
				header := fmt.Sprintf("HTTP/1.1 %d %s\r\nContent-Length: 100\r\nConnection: close\r\n\r\nsensitive-body", status, http.StatusText(status))
				return newMemoryConn(io.MultiReader(strings.NewReader(header), cancelingMemoryReader{cancel: cancel, cause: cause, err: failure})), nil
			}}
			result, err := (&Client{http: &http.Client{Transport: transport}}).DoOnce(ctx, http.MethodPost, "/v1/protected", nil)
			if result != nil || !errors.Is(err, context.Canceled) || !errors.Is(err, cause) || !strings.Contains(err.Error(), "outcome is unknown") || strings.Contains(err.Error(), "sensitive") || attempts.Load() != 1 {
				t.Fatalf("canceled body read: result = %q, error = %v, attempts = %d", result, err, attempts.Load())
			}
			if !strings.Contains(err.Error(), "reconcile before retrying") {
				t.Fatalf("unexpected reconcile guidance for status %d: %v", status, err)
			}
			var response *ResponseError
			if status == http.StatusServiceUnavailable && (!errors.As(err, &response) || response.StatusCode != status) {
				t.Fatalf("response status lost: %v", err)
			}
		})
	}

	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprintf("direct canceled body read retains independent error status %d", status), func(t *testing.T) {
			var attempts atomic.Int32
			cause := errors.New("sensitive cancellation cause")
			failure := errors.New("sensitive independent read failure")
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			httpClient := &http.Client{Transport: memoryRoundTripper(func(*http.Request) (*http.Response, error) {
				attempts.Add(1)
				return &http.Response{
					StatusCode: status,
					Header:     make(http.Header),
					Body:       io.NopCloser(cancelingMemoryReader{cancel: cancel, cause: cause, err: failure}),
				}, nil
			})}
			result, err := (&Client{}).exchangeWithLimit(httpClient, ctx, http.MethodPost, "/v1/protected", nil, nil, 4<<20)
			if result != nil || !errors.Is(err, failure) || !errors.Is(err, context.Canceled) || !errors.Is(err, cause) || strings.Contains(err.Error(), "sensitive") || attempts.Load() != 1 {
				t.Fatalf("direct canceled body: result = %q, error = %v, attempts = %d", result, err, attempts.Load())
			}
			if status == http.StatusOK {
				if _, ok := err.(*onceBadSuccess); !ok {
					t.Fatalf("expected observed-success marker, got %T", err)
				}
			} else {
				var response *ResponseError
				if !errors.As(err, &response) || response.StatusCode != status {
					t.Fatalf("response status lost: %v", err)
				}
			}
		})
	}

	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprintf("oversized interrupted status %d", status), func(t *testing.T) {
			var attempts atomic.Int32
			failure := errors.New("sensitive-read-error")
			body := strings.Repeat("x", (4<<20)+1)
			transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
				attempts.Add(1)
				header := fmt.Sprintf("HTTP/1.1 %d %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", status, http.StatusText(status), len(body)+1)
				return newMemoryConn(io.MultiReader(strings.NewReader(header), &finalErrorMemoryReader{reader: strings.NewReader(body), err: failure})), nil
			}}
			result, err := (&Client{http: &http.Client{Transport: transport}}).DoOnce(context.Background(), http.MethodPost, "/v1/protected", nil)
			if result != nil || !errors.Is(err, errOnceResponseTooLarge) || !errors.Is(err, failure) || !strings.Contains(err.Error(), "outcome is unknown") || strings.Contains(err.Error(), "sensitive") {
				t.Fatalf("oversized interrupted response: result = %q, error = %v", result, err)
			}
			var response *ResponseError
			if status == http.StatusServiceUnavailable && (!errors.As(err, &response) || response.StatusCode != status) {
				t.Fatalf("response status lost: %v", err)
			}
			if !strings.Contains(err.Error(), "reconcile before retrying") {
				t.Fatalf("unexpected reconcile guidance for status %d: %v", status, err)
			}
			if got := attempts.Load(); got != 1 {
				t.Fatalf("dial attempts = %d, want 1", got)
			}
		})
	}
}
