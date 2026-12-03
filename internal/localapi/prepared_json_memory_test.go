package localapi

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// This net.Conn implementation holds bytes in memory and opens no socket.
type preparedCaptureConn struct {
	mu    sync.Mutex
	wire  bytes.Buffer
	want  int
	ready chan struct{}
	once  sync.Once
	reply io.Reader
}

func (c *preparedCaptureConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, err := c.wire.Write(p)
	if i := bytes.Index(c.wire.Bytes(), []byte("\r\n\r\n")); i >= 0 && c.wire.Len() >= i+4+c.want {
		c.once.Do(func() { close(c.ready) })
	}
	return n, err
}
func (c *preparedCaptureConn) Read(p []byte) (int, error)     { <-c.ready; return c.reply.Read(p) }
func (*preparedCaptureConn) Close() error                     { return nil }
func (*preparedCaptureConn) LocalAddr() net.Addr              { return nil }
func (*preparedCaptureConn) RemoteAddr() net.Addr             { return nil }
func (*preparedCaptureConn) SetDeadline(time.Time) error      { return nil }
func (*preparedCaptureConn) SetReadDeadline(time.Time) error  { return nil }
func (*preparedCaptureConn) SetWriteDeadline(time.Time) error { return nil }

func TestDoOncePreparedJSONExactWireMemory(t *testing.T) {
	original := []byte(" { \"text\": \"<é>\" } ")
	want := bytes.Clone(original)
	prepared, err := NewPreparedJSON(original)
	if err != nil {
		t.Fatal(err)
	}
	original[2] = 'X' // Constructor must not retain mutable caller memory.
	for _, tc := range []struct {
		name  string
		input any
	}{{"value", prepared}, {"pointer", &prepared}} {
		t.Run(tc.name, func(t *testing.T) {
			conn := &preparedCaptureConn{want: len(want), ready: make(chan struct{}), reply: strings.NewReader("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\n{}")}
			var dials atomic.Int32
			client := &Client{http: &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { dials.Add(1); return conn, nil }}}}
			result, err := client.DoOnce(context.Background(), "POST", "/v1/example", tc.input)
			if err != nil || string(result) != "{}" || dials.Load() != 1 {
				t.Fatalf("result=%q error=%v dials=%d", result, err, dials.Load())
			}
			conn.mu.Lock()
			wire := bytes.Clone(conn.wire.Bytes())
			conn.mu.Unlock()
			req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(wire)))
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(req.Body)
			if err != nil || !bytes.Equal(body, want) {
				t.Fatalf("prepared bytes changed: %q %v", body, err)
			}
			for _, invalid := range []any{PreparedJSON{}, (*PreparedJSON)(nil), &PreparedJSON{}} {
				if _, err := client.DoOnce(context.Background(), "POST", "/v1/example", invalid); err == nil || dials.Load() != 1 || strings.Contains(err.Error(), "unknown") {
					t.Fatalf("invalid prepared body dispatched or reported uncertain: %v", err)
				}
			}
		})
	}
}

func TestDoOncePreparedJSONLimitWireMemory(t *testing.T) {
	const prefix, suffix = `{"task":"`, `"}`
	raw := []byte(prefix + strings.Repeat("x", (1<<20)-len(prefix)-len(suffix)) + suffix)
	prepared, err := NewPreparedJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	conn := &preparedCaptureConn{want: len(raw), ready: make(chan struct{}), reply: strings.NewReader("HTTP/1.1 503 Service Unavailable\r\nContent-Length: 2\r\n\r\n{}")}
	var dials atomic.Int32
	client := &Client{http: &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { dials.Add(1); return conn, nil }}}}
	_, err = client.DoOnce(context.Background(), "POST", "/v1/runs/run/delegations-v2", prepared)
	var status *ResponseError
	if !errors.As(err, &status) || status.StatusCode != 503 || dials.Load() != 1 {
		t.Fatalf("response=%v dials=%d", err, dials.Load())
	}
	conn.mu.Lock()
	wire := bytes.Clone(conn.wire.Bytes())
	conn.mu.Unlock()
	req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(wire)))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(req.Body)
	if err != nil || !bytes.Equal(body, raw) {
		t.Fatalf("boundary bytes changed: length=%d error=%v", len(body), err)
	}
}

func TestDoPreparedJSONNilPointerLegacyMemory(t *testing.T) {
	conn := &preparedCaptureConn{want: len("null"), ready: make(chan struct{}), reply: strings.NewReader("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\n{}")}
	var dials atomic.Int32
	client := &Client{http: &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { dials.Add(1); return conn, nil }}}}
	if _, err := client.Do(context.Background(), "POST", "/v1/example", (*PreparedJSON)(nil)); err != nil || dials.Load() != 1 {
		t.Fatalf("legacy nil-pointer request: %v dials=%d", err, dials.Load())
	}
	conn.mu.Lock()
	wire := bytes.Clone(conn.wire.Bytes())
	conn.mu.Unlock()
	req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(wire)))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(req.Body)
	if err != nil || string(body) != "null" {
		t.Fatalf("legacy body=%q error=%v", body, err)
	}
}
