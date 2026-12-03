package provider

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"time"
)

// StdioWorkerGatewayCertificate is the public, ephemeral certificate the
// container-side bridge must pin. It contains no worker credential.
const StdioWorkerGatewayCertificate = "AGENT_COMMANDER_STDIO_GATEWAY_CERT"

// StdioWorkerGateway exposes one worker's existing authenticated forward over
// a caller-owned full-duplex stream. It does not establish process isolation.
type StdioWorkerGateway struct {
	certificate     tls.Certificate
	publicCert      string
	forward         string
	closeForward    func()
	mu              sync.Mutex
	used            bool
	closed          bool
	stream          io.ReadWriteCloser
	workerToken     string
	admission       WorkerGatewayAdmission
	requestSequence atomic.Uint64
	activeHandlers  int
	handlersDrained chan struct{}
}

// WorkerGatewayStage identifies when a trusted host checks current authority.
type WorkerGatewayStage string

const (
	WorkerGatewayRequestStage WorkerGatewayStage = "request"
	WorkerGatewayHeadersStage WorkerGatewayStage = "response_headers"
	WorkerGatewayBodyStage    WorkerGatewayStage = "response_body"
)

var errWorkerGatewayDenied = errors.New("worker gateway authorization denied")

// WorkerGatewayRequest contains observations about one forwarded request.
// URI and status do not establish identity, target, or authority. The trusted
// host must resolve the operation and target using service-owned records and
// bind the independently authenticated principal and worker in the admission
// implementation. Authorization headers and request bodies are omitted;
// the untrusted URI may contain sensitive query data and must not be logged.
// RequestID is assigned locally per gateway and correlates stages only; it is
// not identity, authority, a durable receipt or evidence of completion. IDs
// can repeat across gateways or restarts. No completion event is provided;
// admission implementations must not rely on one to release retained state.
// All HTTP request headers are untrusted input, including any guest-supplied
// header that resembles a correlation ID.
type WorkerGatewayRequest struct {
	RequestID  uint64
	Method     string
	RequestURI string
	Stage      WorkerGatewayStage
	StatusCode int
}

type workerGatewayRequestIDKey struct{}

func (g *StdioWorkerGateway) bindRequestID(r *http.Request) (*http.Request, error) {
	for {
		last := g.requestSequence.Load()
		if last == ^uint64(0) {
			return nil, errors.New("worker gateway request correlation exhausted")
		}
		if g.requestSequence.CompareAndSwap(last, last+1) {
			return r.WithContext(context.WithValue(r.Context(), workerGatewayRequestIDKey{}, last+1)), nil
		}
	}
}

func workerGatewayObservation(r *http.Request, stage WorkerGatewayStage, status int) (WorkerGatewayRequest, error) {
	id, ok := r.Context().Value(workerGatewayRequestIDKey{}).(uint64)
	if !ok || id == 0 {
		return WorkerGatewayRequest{}, errWorkerGatewayDenied
	}
	return WorkerGatewayRequest{RequestID: id, Method: r.Method, RequestURI: r.URL.RequestURI(), Stage: stage, StatusCode: status}, nil
}

// WorkerGatewayAdmission checks current service authority. Implementations
// must be safe for concurrent calls and honor context cancellation. It is a
// supplementary transport gate, not a substitute for operation/argument
// authorization inside the service.
type WorkerGatewayAdmission interface {
	Authorize(context.Context, WorkerGatewayRequest) error
}

const (
	workerGatewayRequestLimit  = 1 << 20
	workerGatewayResponseLimit = 4 << 20
	workerGatewayConcurrency   = 16
	workerGatewayRequestTime   = 2 * time.Minute
)

// NewAuthorizedStdioWorkerGateway requires a host-owned admission evaluator.
// It permits 16 concurrent requests, at most 1 MiB per request and 4 MiB per
// response, and a two-minute request duration. It rejects redirects. This
// transport does not itself establish production isolation.
func NewAuthorizedStdioWorkerGateway(ownerSocket, workerToken string, admission WorkerGatewayAdmission) (*StdioWorkerGateway, error) {
	if admission == nil {
		return nil, errors.New("worker gateway admission is required")
	}
	switch value := reflect.ValueOf(admission); value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		if value.IsNil() {
			return nil, errors.New("worker gateway admission is required")
		}
	}
	return newStdioWorkerGateway(ownerSocket, workerToken, admission)
}

func newStdioWorkerGateway(ownerSocket, workerToken string, admission WorkerGatewayAdmission) (*StdioWorkerGateway, error) {
	forward, closeForward, err := startWorkerForward(ownerSocket, workerToken)
	if err != nil {
		return nil, err
	}
	cert, public, err := newGatewayCertificate()
	if err != nil {
		closeForward()
		return nil, err
	}
	return &StdioWorkerGateway{certificate: cert, publicCert: base64.StdEncoding.EncodeToString(public), forward: forward, closeForward: closeForward, workerToken: workerToken, admission: admission}, nil
}

func (g *StdioWorkerGateway) Certificate() string { return g.publicCert }

func (g *StdioWorkerGateway) Close() {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	g.closed = true
	stream := g.stream
	g.mu.Unlock()
	if stream != nil {
		_ = stream.Close()
	}
	g.closeForward()
}

// WaitHandlers waits for admission-enabled HTTP handlers already in progress
// when Close marked this gateway closed. Close must be called first; the nil
// admission fixture has no tracked handlers. This does not wait for Close's
// stream or forward cleanup, upstream work, or worker termination, and cannot
// undo external effects. A handler tracked before Close may reach admission
// and dispatch afterward; a trusted gate must independently deny a revoked
// lease. Waiting to acquire the gateway mutex is not context-interruptible;
// once acquired, ctx bounds the channel wait. A handler that does not return
// can outlive ctx.
func (g *StdioWorkerGateway) WaitHandlers(ctx context.Context) error {
	if g == nil || ctx == nil {
		return errors.New("gateway and wait context are required")
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(err, context.Cause(ctx))
	}
	g.mu.Lock()
	if !g.closed || g.admission == nil {
		g.mu.Unlock()
		return errors.New("gateway must be closed and admission enabled")
	}
	drained := g.handlersDrained
	g.mu.Unlock()
	if drained != nil {
		select {
		case <-drained:
		case <-ctx.Done():
		}
	}
	return errors.Join(ctx.Err(), context.Cause(ctx))
}

func (g *StdioWorkerGateway) beginHandler() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	if g.activeHandlers == 0 {
		g.handlersDrained = make(chan struct{})
	}
	g.activeHandlers++
	return true
}

func (g *StdioWorkerGateway) endHandler() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.activeHandlers--
	if g.activeHandlers == 0 {
		close(g.handlersDrained)
	}
}

// Serve owns stream and the worker forward until ctx ends or the peer disconnects.
func (g *StdioWorkerGateway) Serve(ctx context.Context, stream io.ReadWriteCloser) error {
	g.mu.Lock()
	if g.closed || g.used {
		g.mu.Unlock()
		return errors.New("worker gateway stream has already been used")
	}
	g.used = true
	g.stream = stream
	g.mu.Unlock()
	defer g.Close()
	conn := newGatewayStreamConn(stream)
	listener := &gatewayListener{conn: conn, done: make(chan struct{})}
	go func() { <-conn.done; _ = listener.Close() }()
	dialer := net.Dialer{Timeout: 3 * time.Second}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, "unix", g.forward)
	}, ResponseHeaderTimeout: 30 * time.Second}
	if g.admission != nil {
		// Avoid an implicit retry on a stale reused connection. The service owns
		// mutation receipts and any deliberate retry after an uncertain outcome.
		transport.DisableKeepAlives = true
	}
	defer transport.CloseIdleConnections()
	proxy := &httputil.ReverseProxy{Transport: transport, Rewrite: g.rewriteRequest}
	if g.admission != nil {
		proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, errWorkerGatewayDenied) {
				http.Error(w, "worker response not authorized", http.StatusForbidden)
				return
			}
			http.Error(w, "worker gateway unavailable", http.StatusBadGateway)
		}
		proxy.ModifyResponse = g.authorizeResponse
	}
	slots := make(chan struct{}, workerGatewayConcurrency)
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, TLSConfig: &tls.Config{Certificates: []tls.Certificate{g.certificate}, MinVersion: tls.VersionTLS12}, Handler: g.requestHandler(proxy, slots)}
	stop := context.AfterFunc(ctx, func() { _ = server.Close(); _ = listener.Close(); _ = conn.Close() })
	defer stop()
	defer listener.Close()
	defer conn.Close()
	err := server.ServeTLS(listener, "", "")
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, io.EOF) || ctx.Err() != nil {
		return nil
	}
	return err
}

func (g *StdioWorkerGateway) rewriteRequest(r *httputil.ProxyRequest) {
	r.SetURL(&url.URL{Scheme: "http", Host: "worker-forward"})
	if g.admission != nil {
		// The authorized handler validates the query before this rewrite. The
		// proxy may otherwise re-encode even valid bytes under GODEBUG settings.
		r.Out.URL.RawQuery = r.In.URL.RawQuery
		r.Out.URL.ForceQuery = r.In.URL.ForceQuery
	}
}

func (g *StdioWorkerGateway) authorizeResponse(response *http.Response) error {
	if response.Request == nil {
		return errWorkerGatewayDenied
	}
	request := response.Request
	observation, err := workerGatewayObservation(request, WorkerGatewayHeadersStage, response.StatusCode)
	if err != nil {
		return err
	}
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		return errors.New("worker gateway does not forward redirects")
	}
	if response.ContentLength > workerGatewayResponseLimit {
		return errors.New("worker gateway response exceeds size limit")
	}
	if err := g.authorize(request.Context(), observation); err != nil {
		return err
	}
	observation.Stage = WorkerGatewayBodyStage
	response.Body = &authorizedGatewayBody{ReadCloser: response.Body, context: request.Context(), admission: g, observation: observation, remaining: workerGatewayResponseLimit}
	return nil
}

// requestHandler shares the real gateway's bounded request path with tests;
// IDs are held only in host-side context and never inserted into HTTP headers.
func (g *StdioWorkerGateway) requestHandler(proxy http.Handler, slots chan struct{}) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			http.Error(w, "HTTP/2 required", http.StatusHTTPVersionNotSupported)
			return
		}
		if g.admission != nil {
			values := r.Header.Values("Authorization")
			if len(values) != 1 || subtle.ConstantTimeCompare([]byte(values[0]), []byte("Bearer "+g.workerToken)) != 1 {
				http.Error(w, "worker credential required", http.StatusUnauthorized)
				return
			}
			// ReverseProxy may clean an invalid query when rewriting. Reject it
			// before admission so each stage observes the same valid URI bytes.
			if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
				http.Error(w, "invalid worker request query", http.StatusBadRequest)
				return
			}
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				http.Error(w, "worker gateway is busy", http.StatusTooManyRequests)
				return
			}
			if !g.beginHandler() {
				http.Error(w, "worker gateway is closed", http.StatusServiceUnavailable)
				return
			}
			defer g.endHandler()
			ctx, cancel := context.WithTimeout(r.Context(), workerGatewayRequestTime)
			defer cancel()
			r = r.WithContext(ctx)
			controller := http.NewResponseController(w)
			if err := controller.SetReadDeadline(time.Now().Add(workerGatewayRequestTime)); err != nil {
				http.Error(w, "worker request deadline unavailable", http.StatusServiceUnavailable)
				return
			}
			if r.ContentLength > workerGatewayRequestLimit {
				http.Error(w, "worker request exceeds size limit", http.StatusRequestEntityTooLarge)
				return
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, workerGatewayRequestLimit+1))
			_ = controller.SetReadDeadline(time.Time{})
			if err != nil || len(body) > workerGatewayRequestLimit {
				http.Error(w, "worker request exceeds size limit", http.StatusRequestEntityTooLarge)
				return
			}
			_ = r.Body.Close()
			r.Body = io.NopCloser(bytes.NewReader(body))
			r.ContentLength = int64(len(body))
			r, err = g.bindRequestID(r)
			if err != nil {
				http.Error(w, "worker gateway unavailable", http.StatusServiceUnavailable)
				return
			}
			observation, err := workerGatewayObservation(r, WorkerGatewayRequestStage, 0)
			if err != nil || g.authorize(r.Context(), observation) != nil {
				http.Error(w, "worker request not authorized", http.StatusForbidden)
				return
			}
		}
		proxy.ServeHTTP(w, r)
	})
}

func (g *StdioWorkerGateway) authorize(ctx context.Context, observation WorkerGatewayRequest) error {
	if err := ctx.Err(); err != nil {
		return errWorkerGatewayDenied
	}
	if err := g.admission.Authorize(ctx, observation); err != nil {
		return errWorkerGatewayDenied
	}
	if err := ctx.Err(); err != nil {
		return errWorkerGatewayDenied
	}
	return nil
}

// authorizedGatewayBody checks authority before and after every blocking read.
// A denial stops subsequent bytes; it cannot retract bytes already delivered.
type authorizedGatewayBody struct {
	io.ReadCloser
	context     context.Context
	admission   *StdioWorkerGateway
	observation WorkerGatewayRequest
	remaining   int64
}

func (b *authorizedGatewayBody) Read(p []byte) (int, error) {
	if err := b.admission.authorize(b.context, b.observation); err != nil {
		return 0, err
	}
	if int64(len(p)) > b.remaining+1 {
		p = p[:b.remaining+1]
	}
	n, err := b.ReadCloser.Read(p)
	if authErr := b.admission.authorize(b.context, b.observation); authErr != nil {
		return 0, authErr
	}
	if int64(n) > b.remaining {
		return 0, errors.New("worker gateway response exceeds size limit")
	}
	b.remaining -= int64(n)
	return n, err
}

func newGatewayCertificate() (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "worker-gateway"}, DNSNames: []string{"worker-gateway"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, der, nil
}

// RunStdioWorkerGateway exposes a private local Unix socket over the pinned
// host stream. The peer's bearer credential is preserved unchanged.
func RunStdioWorkerGateway(ctx context.Context, socket, encodedCert string, stream io.ReadWriteCloser) error {
	defer stream.Close()
	dir, anchoredSocket, err := openGatewaySocketDir(socket)
	if err != nil {
		return err
	}
	defer dir.Close()
	if _, err := os.Lstat(anchoredSocket); !errors.Is(err, os.ErrNotExist) {
		return errors.New("gateway socket path already exists or is inaccessible")
	}
	transport, conn, err := connectStdioWorkerGateway(ctx, encodedCert, stream)
	if err != nil {
		return err
	}
	defer transport.CloseIdleConnections()
	listener, err := net.Listen("unix", anchoredSocket)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := os.Chmod(anchoredSocket, 0600); err != nil {
		return err
	}
	proxy := &httputil.ReverseProxy{Transport: transport, Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(&url.URL{Scheme: "https", Host: "worker-gateway"}) }}
	server := &http.Server{Handler: proxy, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second}
	go func() { <-conn.done; _ = server.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = server.Close(); _ = listener.Close(); _ = conn.Close() })
	defer stop()
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) || ctx.Err() != nil {
		return nil
	}
	return err
}

func connectStdioWorkerGateway(ctx context.Context, encodedCert string, stream io.ReadWriteCloser) (*http.Transport, *gatewayStreamConn, error) {
	der, err := base64.StdEncoding.DecodeString(encodedCert)
	if err != nil {
		return nil, nil, errors.New("invalid gateway certificate")
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, errors.New("invalid gateway certificate")
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	conn := newGatewayStreamConn(stream)
	var once sync.Once
	transport := &http.Transport{ForceAttemptHTTP2: true, MaxConnsPerHost: 1, TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "worker-gateway", MinVersion: tls.VersionTLS12}, DialContext: func(context.Context, string, string) (net.Conn, error) {
		var result net.Conn
		once.Do(func() { result = conn })
		if result == nil {
			return nil, errors.New("worker gateway stream is closed")
		}
		return result, nil
	}}
	// Establish and verify the single HTTP/2 connection before accepting local
	// clients. The worker forward must reject this credential-free request.
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://worker-gateway/", nil)
	response, err := client.Do(req)
	if err != nil {
		transport.CloseIdleConnections()
		return nil, nil, fmt.Errorf("connect worker gateway: %w", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized || response.ProtoMajor != 2 {
		transport.CloseIdleConnections()
		return nil, nil, errors.New("worker gateway failed peer or authorization check")
	}
	return transport, conn, nil
}

type gatewayAddr string

func (a gatewayAddr) Network() string { return "stdio" }
func (a gatewayAddr) String() string  { return string(a) }

type gatewayStreamConn struct {
	stream io.ReadWriteCloser
	done   chan struct{}
	once   sync.Once
}

func newGatewayStreamConn(stream io.ReadWriteCloser) *gatewayStreamConn {
	return &gatewayStreamConn{stream: stream, done: make(chan struct{})}
}

func (c *gatewayStreamConn) Read(p []byte) (int, error) {
	n, err := c.stream.Read(p)
	if err != nil {
		c.once.Do(func() { close(c.done) })
	}
	return n, err
}

func (c *gatewayStreamConn) Write(p []byte) (int, error) {
	n, err := c.stream.Write(p)
	if err != nil {
		c.once.Do(func() { close(c.done) })
	}
	return n, err
}

func (c *gatewayStreamConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return c.stream.Close()
}

func (*gatewayStreamConn) LocalAddr() net.Addr  { return gatewayAddr("local") }
func (*gatewayStreamConn) RemoteAddr() net.Addr { return gatewayAddr("peer") }
func (c *gatewayStreamConn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.SetWriteDeadline(t)
}
func (c *gatewayStreamConn) SetReadDeadline(t time.Time) error {
	if stream, ok := c.stream.(interface{ SetReadDeadline(time.Time) error }); ok {
		return stream.SetReadDeadline(t)
	}
	return os.ErrNoDeadline
}
func (c *gatewayStreamConn) SetWriteDeadline(t time.Time) error {
	if stream, ok := c.stream.(interface{ SetWriteDeadline(time.Time) error }); ok {
		return stream.SetWriteDeadline(t)
	}
	return os.ErrNoDeadline
}

type gatewayListener struct {
	conn   net.Conn
	once   sync.Once
	closed sync.Once
	done   chan struct{}
}

func (l *gatewayListener) Accept() (net.Conn, error) {
	var first bool
	l.once.Do(func() { first = true })
	if first {
		return l.conn, nil
	}
	<-l.done
	return nil, io.EOF
}
func (l *gatewayListener) Close() error { l.closed.Do(func() { close(l.done) }); return nil }
func (*gatewayListener) Addr() net.Addr { return gatewayAddr("host") }
