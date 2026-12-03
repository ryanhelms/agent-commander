package localapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDoOnceFixedRefusalAndUntrustedErrorsMemory(t *testing.T) {
	const expected = "{\"error\":\"protected execution is unavailable\"}\n"
	rule := FixedRefusal{StatusCode: 503, Body: expected, Message: "protected execution is unavailable"}
	cases := []struct {
		status  int
		body    string
		matched bool
	}{
		{503, expected, true},
		{503, strings.TrimSpace(expected), false},
		{503, expected + `{"error":"sensitive"}`, false},
		{503, `{"error":"protected execution is unavailable","extra":"sensitive"}`, false},
		{503, `{"error":"protected execution is unavailable","error":"sensitive"}`, false},
		{307, `{"error":"sensitive\ntext"}`, false},
		{400, "sensitive\x1b[31m\ntext", false},
		{500, "{sensitive", false},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%d/%t/%d", tc.status, tc.matched, len(tc.body)), func(t *testing.T) {
			var attempts atomic.Int32
			transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
				attempts.Add(1)
				header := fmt.Sprintf("HTTP/1.1 %d sensitive-reason\r\nLocation: /v1/legacy\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", tc.status, len(tc.body))
				return newMemoryConn(io.MultiReader(strings.NewReader(header), strings.NewReader(tc.body))), nil
			}}
			client := &Client{http: &http.Client{Transport: transport}}
			result, err := client.DoOnceWithRefusal(context.Background(), http.MethodPost, "/v1/protected", nil, rule)
			var response *ResponseError
			if result != nil || !errors.As(err, &response) || response.StatusCode != tc.status || attempts.Load() != 1 ||
				!strings.Contains(err.Error(), "outcome is unknown") || !strings.Contains(err.Error(), "reconcile before retrying") || strings.Contains(err.Error(), "sensitive") ||
				strings.ContainsAny(err.Error(), "\n\r\x1b") {
				t.Fatalf("status=%d result=%q err=%v attempts=%d", tc.status, result, err, attempts.Load())
			}
			if strings.Contains(err.Error(), rule.Message) != tc.matched {
				t.Fatalf("status=%d matched=%t err=%v", tc.status, tc.matched, err)
			}
		})
	}
	t.Run("default one-shot has no refusal rule", func(t *testing.T) {
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			header := fmt.Sprintf("HTTP/1.1 503 Service Unavailable\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", len(expected))
			return newMemoryConn(io.MultiReader(strings.NewReader(header), strings.NewReader(expected))), nil
		}}
		_, err := (&Client{http: &http.Client{Transport: transport}}).DoOnce(context.Background(), http.MethodPost, "/v1/protected", nil)
		if err == nil || !strings.Contains(err.Error(), "HTTP 503") || strings.Contains(err.Error(), rule.Message) {
			t.Fatalf("default one-shot disclosed body: %v", err)
		}
	})
	t.Run("interrupted matching prefix is not a fixed refusal", func(t *testing.T) {
		failure := errors.New("sensitive independent read failure")
		transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			header := fmt.Sprintf("HTTP/1.1 503 Service Unavailable\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", len(expected)+1)
			return newMemoryConn(io.MultiReader(strings.NewReader(header), &finalErrorMemoryReader{reader: strings.NewReader(expected), err: failure})), nil
		}}
		_, err := (&Client{http: &http.Client{Transport: transport}}).DoOnceWithRefusal(context.Background(), http.MethodPost, "/v1/protected", nil, rule)
		var response *ResponseError
		if !errors.As(err, &response) || response.StatusCode != 503 || !errors.Is(err, failure) ||
			!strings.Contains(err.Error(), "outcome is unknown") || strings.Contains(err.Error(), rule.Message) || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("interrupted response exposed or lost evidence: %v", err)
		}
	})
	var attempts atomic.Int32
	transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		attempts.Add(1)
		return nil, errors.New("unexpected dispatch")
	}}
	client := &Client{http: &http.Client{Transport: transport}}
	if _, err := client.DoOnceWithRefusal(context.Background(), http.MethodPost, "/v1/protected", nil, FixedRefusal{StatusCode: 503, Body: expected, Message: "bad\nmessage"}); err == nil || attempts.Load() != 0 {
		t.Fatalf("invalid rule dispatched: %v, attempts=%d", err, attempts.Load())
	}
}

func TestOrdinaryDoRetainsErrorBodyMemory(t *testing.T) {
	transport := memoryRoundTripper(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 400, Status: "400 Bad Request", Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"legacy detail"}`))}, nil
	})
	_, err := (&Client{http: &http.Client{Transport: transport}}).Do(context.Background(), http.MethodPost, "/v1/example", nil)
	var response *ResponseError
	if !errors.As(err, &response) || response.StatusCode != 400 || !strings.Contains(err.Error(), "legacy detail") {
		t.Fatalf("ordinary API error changed: %v", err)
	}
}
