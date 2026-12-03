package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type correlationTransport func(*http.Request) (*http.Response, error)

func (f correlationTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type correlationRecorder struct{ *httptest.ResponseRecorder }

func (w correlationRecorder) SetReadDeadline(time.Time) error { return nil }

// The real gateway request/response handlers run against an in-memory
// RoundTripper. No socket, filesystem, process or real credential is used.
func TestGatewayCorrelationConcurrentSameRouteInMemory(t *testing.T) {
	var mu sync.Mutex
	stages := make(map[uint64]map[WorkerGatewayStage]int)
	const rawURI = "/same?x=%2f&x=a+b&empty="
	g := &StdioWorkerGateway{workerToken: "synthetic", admission: gatewayAdmissionFunc(func(_ context.Context, obs WorkerGatewayRequest) error {
		mu.Lock()
		defer mu.Unlock()
		if obs.RequestURI != rawURI {
			t.Errorf("stage %s changed valid URI bytes: %q", obs.Stage, obs.RequestURI)
		}
		if stages[obs.RequestID] == nil {
			stages[obs.RequestID] = make(map[WorkerGatewayStage]int)
		}
		stages[obs.RequestID][obs.Stage]++
		return nil
	})}
	entered, release := make(chan string, 2), make(chan struct{})
	proxy := &httputil.ReverseProxy{
		Rewrite: g.rewriteRequest,
		Transport: correlationTransport(func(r *http.Request) (*http.Response, error) {
			entered <- r.Header.Get("X-Agent-Commander-Request-ID")
			<-release
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok")), ContentLength: 2, Request: r}, nil
		}),
		ModifyResponse: g.authorizeResponse,
	}
	handler := g.requestHandler(proxy, make(chan struct{}, workerGatewayConcurrency))
	results := make(chan *httptest.ResponseRecorder, 2)
	for i := 0; i < 2; i++ {
		go func() {
			req := httptest.NewRequest(http.MethodPost, "https://worker-gateway"+rawURI, strings.NewReader("{}"))
			req.ProtoMajor = 2
			req.Header.Set("Authorization", "Bearer synthetic")
			req.Header.Set("X-Agent-Commander-Request-ID", "999") // untrusted guest input
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(correlationRecorder{recorder}, req)
			results <- recorder
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case header := <-entered:
			if header != "999" {
				t.Errorf("upstream header = %q, want unchanged guest input", header)
			}
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("requests did not reach the transport concurrently")
		}
	}
	close(release)
	for i := 0; i < 2; i++ {
		select {
		case response := <-results:
			if response.Code != http.StatusOK || response.Body.String() != "ok" || response.Header().Get("X-Agent-Commander-Request-ID") != "" {
				t.Fatalf("unexpected response: %d %q", response.Code, response.Body.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatal("request did not finish")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(stages) != 2 {
		t.Fatalf("got %d distinct correlations", len(stages))
	}
	for id, seen := range stages {
		if id == 0 || id == 999 || seen[WorkerGatewayRequestStage] != 1 || seen[WorkerGatewayHeadersStage] != 1 || seen[WorkerGatewayBodyStage] < 1 {
			t.Fatalf("correlation %d: %v", id, seen)
		}
	}
}

func TestGatewayCorrelationFailsClosedInMemory(t *testing.T) {
	var upstream atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	g := &StdioWorkerGateway{workerToken: "synthetic", admission: gatewayAdmissionFunc(func(_ context.Context, obs WorkerGatewayRequest) error {
		if obs.Stage == WorkerGatewayRequestStage {
			cancel()
		}
		return nil
	})}
	proxy := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { upstream.Add(1) })
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "https://worker-gateway/same", strings.NewReader("{}"))
	req.ProtoMajor = 2
	req.Header.Set("Authorization", "Bearer synthetic")
	recorder := httptest.NewRecorder()
	g.requestHandler(proxy, make(chan struct{}, 1)).ServeHTTP(correlationRecorder{recorder}, req)
	if recorder.Code != http.StatusForbidden || upstream.Load() != 0 {
		t.Fatalf("cancelled admission status=%d upstream=%d", recorder.Code, upstream.Load())
	}
	missing := httptest.NewRequest(http.MethodGet, "https://worker-gateway/same", nil)
	if err := g.authorizeResponse(&http.Response{Request: missing, StatusCode: http.StatusOK}); !errors.Is(err, errWorkerGatewayDenied) {
		t.Fatalf("missing correlation: %v", err)
	}
	g.requestSequence.Store(^uint64(0))
	req = httptest.NewRequest(http.MethodPost, "https://worker-gateway/same", strings.NewReader("{}"))
	req.ProtoMajor = 2
	req.Header.Set("Authorization", "Bearer synthetic")
	recorder = httptest.NewRecorder()
	g.requestHandler(proxy, make(chan struct{}, 1)).ServeHTTP(correlationRecorder{recorder}, req)
	if recorder.Code != http.StatusServiceUnavailable || upstream.Load() != 0 {
		t.Fatalf("exhausted correlation status=%d upstream=%d", recorder.Code, upstream.Load())
	}
}

// Run this selector with both default settings and
// GODEBUG=urlmaxqueryparams=10000 supplied to the test process.
func TestGatewayRewritePreservesEmptyQueryInMemory(t *testing.T) {
	var observed []string
	g := &StdioWorkerGateway{workerToken: "synthetic", admission: gatewayAdmissionFunc(func(_ context.Context, obs WorkerGatewayRequest) error {
		observed = append(observed, obs.RequestURI)
		return nil
	})}
	var upstreamURI string
	proxy := &httputil.ReverseProxy{
		Rewrite: g.rewriteRequest,
		Transport: correlationTransport(func(r *http.Request) (*http.Response, error) {
			upstreamURI = r.URL.RequestURI()
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok")), ContentLength: 2, Request: r}, nil
		}),
		ModifyResponse: g.authorizeResponse,
	}
	req := httptest.NewRequest(http.MethodPost, "https://worker-gateway/same?", strings.NewReader("{}"))
	req.ProtoMajor = 2
	req.Header.Set("Authorization", "Bearer synthetic")
	recorder := httptest.NewRecorder()
	g.requestHandler(proxy, make(chan struct{}, 1)).ServeHTTP(correlationRecorder{recorder}, req)
	if recorder.Code != http.StatusOK || upstreamURI != "/same?" || len(observed) < 3 {
		t.Fatalf("status=%d upstream=%q observations=%v", recorder.Code, upstreamURI, observed)
	}
	for _, uri := range observed {
		if uri != "/same?" {
			t.Fatalf("observed URI %q", uri)
		}
	}
}

func TestGatewayLegacyRewriteMatchesOriginalInMemory(t *testing.T) {
	g := &StdioWorkerGateway{}
	var uris []string
	transport := correlationTransport(func(r *http.Request) (*http.Response, error) {
		uris = append(uris, r.URL.RequestURI())
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok")), ContentLength: 2, Request: r}, nil
	})
	for _, rewrite := range []func(*httputil.ProxyRequest){
		g.rewriteRequest,
		func(r *httputil.ProxyRequest) { r.SetURL(&url.URL{Scheme: "http", Host: "worker-forward"}) },
	} {
		proxy := &httputil.ReverseProxy{Rewrite: rewrite, Transport: transport}
		req := httptest.NewRequest(http.MethodGet, "https://worker-gateway/same?x=%2f&x=a+b&empty=", nil)
		req.ProtoMajor = 2
		response := httptest.NewRecorder()
		g.requestHandler(proxy, make(chan struct{}, 1)).ServeHTTP(response, req)
		if response.Code != http.StatusOK {
			t.Fatalf("legacy rewrite status=%d", response.Code)
		}
	}
	if len(uris) != 2 || uris[0] != uris[1] {
		t.Fatalf("legacy rewrite differs from original: %v", uris)
	}
}

func TestGatewayRejectsMalformedQueryBeforeAdmissionInMemory(t *testing.T) {
	var admissions, upstream atomic.Int32
	g := &StdioWorkerGateway{workerToken: "synthetic", admission: gatewayAdmissionFunc(func(context.Context, WorkerGatewayRequest) error {
		admissions.Add(1)
		return nil
	})}
	proxy := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { upstream.Add(1) })
	for _, query := range []string{"a=1&bad=%zz", "a=1;b=2", "bad=%"} {
		req := httptest.NewRequest(http.MethodPost, "https://worker-gateway/same", strings.NewReader("{}"))
		req.ProtoMajor = 2
		req.URL.RawQuery = query
		req.Header.Set("Authorization", "Bearer synthetic")
		recorder := httptest.NewRecorder()
		g.requestHandler(proxy, make(chan struct{}, 1)).ServeHTTP(correlationRecorder{recorder}, req)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("query %q status=%d", query, recorder.Code)
		}
	}
	if admissions.Load() != 0 || upstream.Load() != 0 || g.requestSequence.Load() != 0 {
		t.Fatal("malformed query reached admission, allocation or upstream")
	}
}

func TestGatewayCorrelationConcurrentExhaustionInMemory(t *testing.T) {
	g := &StdioWorkerGateway{}
	g.requestSequence.Store(^uint64(0) - 1)
	type outcome struct {
		id  uint64
		err error
	}
	start, results := make(chan struct{}), make(chan outcome, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			r, err := g.bindRequestID(httptest.NewRequest(http.MethodGet, "https://worker-gateway/same", nil))
			if err != nil {
				results <- outcome{err: err}
				return
			}
			obs, err := workerGatewayObservation(r, WorkerGatewayRequestStage, 0)
			results <- outcome{id: obs.RequestID, err: err}
		}()
	}
	close(start)
	succeeded, rejected := 0, 0
	for i := 0; i < 2; i++ {
		got := <-results
		if got.err != nil {
			rejected++
		} else if got.id == ^uint64(0) {
			succeeded++
		} else {
			t.Fatalf("unexpected correlation %d", got.id)
		}
	}
	if succeeded != 1 || rejected != 1 || g.requestSequence.Load() != ^uint64(0) {
		t.Fatalf("success=%d rejection=%d", succeeded, rejected)
	}
}

func TestGatewayCorrelationResponseRevocationInMemory(t *testing.T) {
	for _, denyAt := range []WorkerGatewayStage{WorkerGatewayHeadersStage, WorkerGatewayBodyStage} {
		t.Run(string(denyAt), func(t *testing.T) {
			var seen []WorkerGatewayRequest
			bodyChecks := 0
			g := &StdioWorkerGateway{admission: gatewayAdmissionFunc(func(_ context.Context, obs WorkerGatewayRequest) error {
				seen = append(seen, obs)
				if obs.Stage == WorkerGatewayBodyStage {
					bodyChecks++
				}
				if obs.Stage == denyAt && (denyAt != WorkerGatewayBodyStage || bodyChecks == 2) {
					return errors.New("synthetic revoked authority")
				}
				return nil
			})}
			req, err := g.bindRequestID(httptest.NewRequest(http.MethodGet, "https://worker-gateway/same", nil))
			if err != nil {
				t.Fatal(err)
			}
			response := &http.Response{Request: req, StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("private")), ContentLength: 7}
			err = g.authorizeResponse(response)
			if denyAt == WorkerGatewayHeadersStage {
				if !errors.Is(err, errWorkerGatewayDenied) {
					t.Fatalf("header denial: %v", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				buf := make([]byte, 16)
				n, err := response.Body.Read(buf)
				if n != 0 || !errors.Is(err, errWorkerGatewayDenied) {
					t.Fatalf("revoked body delivered %d bytes: %v", n, err)
				}
			}
			if len(seen) == 0 || seen[0].RequestID == 0 {
				t.Fatal("missing host correlation")
			}
			for _, obs := range seen {
				if obs.RequestID != seen[0].RequestID {
					t.Fatal("response stage changed correlation")
				}
			}
		})
	}
}
