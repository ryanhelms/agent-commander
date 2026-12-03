package provider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type gatewayAdmissionFunc func(context.Context, WorkerGatewayRequest) error

func (f gatewayAdmissionFunc) Authorize(ctx context.Context, request WorkerGatewayRequest) error {
	return f(ctx, request)
}

func authorizedGatewayFixture(t *testing.T, admission WorkerGatewayAdmission, owner http.Handler) *http.Client {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ac-gateway-admission-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	listener, err := net.Listen("unix", filepath.Join(dir, "owner.sock"))
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: owner, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	gate, err := NewAuthorizedStdioWorkerGateway(listener.Addr().String(), "worker-token", admission)
	if err != nil {
		t.Fatal(err)
	}
	host, guest := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- gate.Serve(ctx, host) }()
	transport, _, err := connectStdioWorkerGateway(ctx, gate.Certificate(), guest)
	if err != nil {
		cancel()
		_ = guest.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		transport.CloseIdleConnections()
		_ = guest.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("gateway did not stop")
		}
	})
	return &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func gatewayRequest(t *testing.T, ctx context.Context, client *http.Client, path, token string, body io.Reader) (*http.Response, error) {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://worker-gateway"+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return client.Do(request)
}

func TestAuthorizedGatewayRequiresAdmissionAndWorkerCredential(t *testing.T) {
	if _, err := NewAuthorizedStdioWorkerGateway("/unused", "token", nil); err == nil {
		t.Fatal("accepted missing admission")
	}
	var nilAdmission gatewayAdmissionFunc
	if _, err := NewAuthorizedStdioWorkerGateway("/unused", "token", nilAdmission); err == nil {
		t.Fatal("accepted typed nil admission")
	}
	var admissions, upstream atomic.Int32
	client := authorizedGatewayFixture(t, gatewayAdmissionFunc(func(_ context.Context, request WorkerGatewayRequest) error {
		admissions.Add(1)
		if request.RequestURI == "/denied" {
			return errors.New("denied")
		}
		return nil
	}), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { upstream.Add(1); _, _ = io.WriteString(w, "secret") }))
	for _, tc := range []struct {
		path, token string
		status      int
	}{
		{"/denied", "wrong-token", http.StatusUnauthorized},
		{"/denied", "worker-token", http.StatusForbidden},
	} {
		response, err := gatewayRequest(t, context.Background(), client, tc.path, tc.token, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != tc.status {
			t.Fatalf("%s returned %d", tc.path, response.StatusCode)
		}
	}
	if admissions.Load() != 1 || upstream.Load() != 0 {
		t.Fatalf("admission calls %d, upstream calls %d", admissions.Load(), upstream.Load())
	}
}

func TestAuthorizedGatewayRejectsAmbiguousAuthorizationHeaders(t *testing.T) {
	var admissions, upstream atomic.Int32
	client := authorizedGatewayFixture(t, gatewayAdmissionFunc(func(context.Context, WorkerGatewayRequest) error {
		admissions.Add(1)
		return nil
	}), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstream.Add(1)
		_, _ = io.WriteString(w, "private")
	}))
	for _, tc := range []struct {
		name   string
		values []string
	}{
		{"same credential twice", []string{"Bearer worker-token", "Bearer worker-token"}},
		{"valid then wrong", []string{"Bearer worker-token", "Bearer wrong-token"}},
		{"wrong then valid", []string{"Bearer wrong-token", "Bearer worker-token"}},
		{"joined credentials", []string{"Bearer worker-token, Bearer wrong-token"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodPost, "https://worker-gateway/headers", nil)
			if err != nil {
				t.Fatal(err)
			}
			for i, value := range tc.values {
				name := "Authorization"
				if i%2 != 0 {
					name = "aUtHoRiZaTiOn"
				}
				request.Header.Add(name, value)
			}
			response, err := client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusUnauthorized {
				t.Fatalf("ambiguous header returned %d", response.StatusCode)
			}
		})
	}
	if admissions.Load() != 0 || upstream.Load() != 0 {
		t.Fatalf("ambiguous headers reached admission %d or upstream %d times", admissions.Load(), upstream.Load())
	}
}

func TestAuthorizedGatewayCredentialRotationBeforeHeaders(t *testing.T) {
	var credentialActive atomic.Bool
	credentialActive.Store(true)
	var headerChecks atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	client := authorizedGatewayFixture(t, gatewayAdmissionFunc(func(ctx context.Context, request WorkerGatewayRequest) error {
		if request.Stage == WorkerGatewayHeadersStage {
			headerChecks.Add(1)
		}
		if !credentialActive.Load() {
			return errors.New("credential rotated")
		}
		return ctx.Err()
	}), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, "private-response")
	}))
	type result struct {
		response *http.Response
		err      error
	}
	done := make(chan result, 1)
	go func() {
		response, err := gatewayRequest(t, context.Background(), client, "/rotation", "worker-token", nil)
		done <- result{response, err}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("upstream did not start")
	}
	credentialActive.Store(false)
	close(release)
	select {
	case result := <-done:
		if result.err != nil {
			t.Fatal(result.err)
		}
		defer result.response.Body.Close()
		body, err := io.ReadAll(result.response.Body)
		if err != nil || result.response.StatusCode != http.StatusForbidden || bytes.Contains(body, []byte("private-response")) {
			t.Fatalf("rotated credential returned %d %q: %v", result.response.StatusCode, body, err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("gateway did not deny the rotated credential")
	}
	if headerChecks.Load() != 1 {
		t.Fatalf("current credential was checked %d times before headers", headerChecks.Load())
	}
}

func TestAuthorizedGatewayDeniesHeadersAndRedirects(t *testing.T) {
	client := authorizedGatewayFixture(t, gatewayAdmissionFunc(func(_ context.Context, request WorkerGatewayRequest) error {
		if request.RequestURI == "/header-denied" && request.Stage == WorkerGatewayHeadersStage {
			return errors.New("sensitive admission details")
		}
		return nil
	}), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "https://example.invalid/secret", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "private-response")
	}))
	for _, tc := range []struct {
		path   string
		status int
	}{{"/header-denied", http.StatusForbidden}, {"/redirect", http.StatusBadGateway}} {
		response, err := gatewayRequest(t, context.Background(), client, tc.path, "worker-token", nil)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if response.StatusCode != tc.status || bytes.Contains(body, []byte("private-response")) || bytes.Contains(body, []byte("sensitive admission details")) || response.Header.Get("Location") != "" {
			t.Fatalf("%s returned %d %q", tc.path, response.StatusCode, body)
		}
	}
}

func TestAuthorizedGatewayStopsStreamingAfterRevocation(t *testing.T) {
	var revoked atomic.Bool
	release := make(chan struct{})
	client := authorizedGatewayFixture(t, gatewayAdmissionFunc(func(ctx context.Context, request WorkerGatewayRequest) error {
		if revoked.Load() {
			return errors.New("revoked")
		}
		return ctx.Err()
	}), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "first\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, "private-second\n")
	}))
	response, err := gatewayRequest(t, context.Background(), client, "/stream", "worker-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	first := make([]byte, len("first\n"))
	if _, err := io.ReadFull(response.Body, first); err != nil || string(first) != "first\n" {
		t.Fatalf("first chunk %q: %v", first, err)
	}
	revoked.Store(true)
	close(release)
	rest, err := io.ReadAll(response.Body)
	if err == nil || bytes.Contains(rest, []byte("private-second")) {
		t.Fatalf("revoked stream returned %q: %v", rest, err)
	}
}

func TestAuthorizedGatewayCancelsBlockedUpstreamStream(t *testing.T) {
	upstreamCancelled := make(chan struct{})
	client := authorizedGatewayFixture(t, gatewayAdmissionFunc(func(ctx context.Context, _ WorkerGatewayRequest) error { return ctx.Err() }), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "first\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(upstreamCancelled)
	}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	response, err := gatewayRequest(t, ctx, client, "/blocked-stream", "worker-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	first := make([]byte, len("first\n"))
	if _, err := io.ReadFull(response.Body, first); err != nil || string(first) != "first\n" {
		t.Fatalf("first chunk %q: %v", first, err)
	}
	cancel()
	select {
	case <-upstreamCancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream stream remained active after cancellation")
	}
	result := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, response.Body); result <- err }()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("canceled stream reported successful completion")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("client stream remained active after cancellation")
	}
}

func TestAuthorizedGatewayRejectsOversizeAndCancellation(t *testing.T) {
	var upstream atomic.Int32
	started := make(chan struct{})
	client := authorizedGatewayFixture(t, gatewayAdmissionFunc(func(ctx context.Context, request WorkerGatewayRequest) error {
		if request.RequestURI == "/cancel" && request.Stage == WorkerGatewayRequestStage {
			close(started)
			<-ctx.Done()
			return nil
		}
		return nil
	}), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstream.Add(1)
		if r.URL.Path == "/large-response" {
			w.Header().Set("Content-Length", fmt.Sprint(workerGatewayResponseLimit+1))
		}
	}))
	response, err := gatewayRequest(t, context.Background(), client, "/large-request", "worker-token", strings.NewReader(strings.Repeat("x", workerGatewayRequestLimit+1)))
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("large request returned %d", response.StatusCode)
	}
	unknownLength := io.NopCloser(strings.NewReader(strings.Repeat("x", workerGatewayRequestLimit+1)))
	response, err = gatewayRequest(t, context.Background(), client, "/large-request", "worker-token", unknownLength)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("unknown-length request returned %d", response.StatusCode)
	}
	response, err = gatewayRequest(t, context.Background(), client, "/large-response", "worker-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusBadGateway {
		t.Fatalf("large response returned %d", response.StatusCode)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		response, err := gatewayRequest(t, ctx, client, "/cancel", "worker-token", nil)
		if response != nil {
			_ = response.Body.Close()
		}
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("admission did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("canceled request did not return")
	}
	if upstream.Load() != 1 {
		t.Fatalf("rejected requests reached upstream %d times", upstream.Load())
	}
}

func TestAuthorizedGatewayBoundsUnknownLengthResponse(t *testing.T) {
	client := authorizedGatewayFixture(t, gatewayAdmissionFunc(func(context.Context, WorkerGatewayRequest) error { return nil }), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush()
		_, _ = io.Copy(w, strings.NewReader(strings.Repeat("x", workerGatewayResponseLimit+1)))
	}))
	response, err := gatewayRequest(t, context.Background(), client, "/stream", "worker-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err == nil || len(data) > workerGatewayResponseLimit {
		t.Fatalf("oversize stream returned %d bytes and %v", len(data), err)
	}
}

func TestAuthorizedGatewayBoundsConcurrentAdmission(t *testing.T) {
	started := make(chan struct{}, workerGatewayConcurrency)
	release := make(chan struct{})
	client := authorizedGatewayFixture(t, gatewayAdmissionFunc(func(ctx context.Context, request WorkerGatewayRequest) error {
		if request.Stage == WorkerGatewayRequestStage {
			started <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	done := make(chan error, workerGatewayConcurrency)
	for i := 0; i < workerGatewayConcurrency; i++ {
		go func() {
			response, err := gatewayRequest(t, context.Background(), client, "/wait", "worker-token", nil)
			if response != nil {
				_, _ = io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
			}
			done <- err
		}()
	}
	for i := 0; i < workerGatewayConcurrency; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			close(release)
			t.Fatal("concurrent admission did not start")
		}
	}
	response, err := gatewayRequest(t, context.Background(), client, "/excess", "worker-token", nil)
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusTooManyRequests {
		close(release)
		t.Fatalf("excess request returned %d", response.StatusCode)
	}
	close(release)
	for i := 0; i < workerGatewayConcurrency; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("concurrent request did not finish")
		}
	}
}

func TestAuthorizedGatewayCancelsIncompleteRequestBody(t *testing.T) {
	var upstream atomic.Int32
	client := authorizedGatewayFixture(t, gatewayAdmissionFunc(func(context.Context, WorkerGatewayRequest) error { return nil }), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { upstream.Add(1) }))
	ctx, cancel := context.WithCancel(context.Background())
	reader, writer := io.Pipe()
	defer writer.Close()
	done := make(chan error, 1)
	go func() {
		response, err := gatewayRequest(t, ctx, client, "/partial", "worker-token", reader)
		if response != nil {
			_ = response.Body.Close()
		}
		done <- err
	}()
	written := make(chan error, 1)
	go func() { _, err := writer.Write([]byte("partial")); written <- err }()
	select {
	case err := <-written:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("request body did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("incomplete request did not cancel")
	}
	if upstream.Load() != 0 {
		t.Fatal("incomplete request reached upstream")
	}
}
