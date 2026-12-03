package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type gatewayBlockingBody struct {
	entered chan struct{}
	release chan struct{}
	reader  io.Reader
	once    sync.Once
	err     error
}

// Done signals when WaitHandlers has evaluated its cancellation channel
// after capturing the drain channel, without changing cancellation behavior.
type gatewayWaitContext struct {
	context.Context
	entered chan struct{}
	once    sync.Once
}

func (c *gatewayWaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func (b *gatewayBlockingBody) Read(p []byte) (int, error) {
	b.once.Do(func() {
		close(b.entered)
		select {
		case <-b.release:
		case <-time.After(5 * time.Second):
			b.err = errors.New("body fixture timed out")
		}
	})
	if b.err != nil {
		return 0, b.err
	}
	return b.reader.Read(p)
}
func (*gatewayBlockingBody) Close() error { return nil }

func lifecycleReceive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("lifecycle fixture timed out")
		var zero T
		return zero
	}
}

// This is a bounded liveness observation, not proof that a waiter cannot
// return at every other instant while the handler is still blocked.
func lifecycleObserveBlocked(t *testing.T, ch <-chan error) {
	t.Helper()
	select {
	case err := <-ch:
		t.Fatalf("wait returned before handler release: %v", err)
	case <-time.After(40 * time.Millisecond):
	}
}

func gatewayLifecycleRequest(body io.Reader) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "https://worker-gateway/same", body)
	req.ProtoMajor = 2
	req.Header.Set("Authorization", "Bearer synthetic")
	return req
}

// Only in-memory requests, synthetic credentials and stub cleanup are used.
func TestGatewayWaitHandlersTracksBodyAndCloseInMemory(t *testing.T) {
	var dispatched atomic.Int32
	g := &StdioWorkerGateway{workerToken: "synthetic", closeForward: func() {}, admission: gatewayAdmissionFunc(func(context.Context, WorkerGatewayRequest) error { return nil })}
	handler := g.requestHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		dispatched.Add(1)
		_, _ = io.WriteString(w, "ok")
	}), make(chan struct{}, workerGatewayConcurrency))
	if err := g.WaitHandlers(context.Background()); err == nil {
		t.Fatal("open gateway admitted a drain wait")
	}
	body := &gatewayBlockingBody{entered: make(chan struct{}), release: make(chan struct{}), reader: strings.NewReader("{}")}
	responses := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(correlationRecorder{recorder}, gatewayLifecycleRequest(body))
		responses <- recorder
	}()
	lifecycleReceive(t, body.entered)
	g.Close()
	rejected := httptest.NewRecorder()
	handler.ServeHTTP(correlationRecorder{rejected}, gatewayLifecycleRequest(strings.NewReader("{}")))
	if rejected.Code != http.StatusServiceUnavailable {
		t.Fatalf("request after close: %d", rejected.Code)
	}
	cause := errors.New("synthetic wait cancelled")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(cause)
	if err := g.WaitHandlers(ctx); !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
		t.Fatalf("canceled wait: %v", err)
	}
	ctx, cancel = context.WithCancelCause(context.Background())
	cancelProbe := &gatewayWaitContext{Context: ctx, entered: make(chan struct{})}
	cancelResult := make(chan error, 1)
	go func() { cancelResult <- g.WaitHandlers(cancelProbe) }()
	lifecycleReceive(t, cancelProbe.entered)
	cancel(cause)
	if err := lifecycleReceive(t, cancelResult); !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
		t.Fatalf("interrupted wait: %v", err)
	}
	waitProbe := &gatewayWaitContext{Context: context.Background(), entered: make(chan struct{})}
	finished := make(chan error, 1)
	go func() { finished <- g.WaitHandlers(waitProbe) }()
	lifecycleReceive(t, waitProbe.entered)
	lifecycleObserveBlocked(t, finished)
	close(body.release)
	response := lifecycleReceive(t, responses)
	if response.Code != http.StatusOK || dispatched.Load() != 1 {
		t.Fatalf("already admitted request status=%d calls=%d", response.Code, dispatched.Load())
	}
	if err := lifecycleReceive(t, finished); err != nil {
		t.Fatal(err)
	}
	if err := g.WaitHandlers(context.Background()); err != nil {
		t.Fatalf("repeat wait: %v", err)
	}
}

func TestGatewayWaitHandlersCloseStartRaceInMemory(t *testing.T) {
	for i := 0; i < 20; i++ {
		var calls atomic.Int32
		g := &StdioWorkerGateway{workerToken: "synthetic", closeForward: func() {}, admission: gatewayAdmissionFunc(func(context.Context, WorkerGatewayRequest) error { return nil })}
		handler := g.requestHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }), make(chan struct{}, 1))
		results, closed := make(chan int, 1), make(chan struct{})
		g.mu.Lock()
		go func() {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(correlationRecorder{recorder}, gatewayLifecycleRequest(strings.NewReader("{}")))
			results <- recorder.Code
		}()
		go func() { g.Close(); close(closed) }()
		g.mu.Unlock()
		lifecycleReceive(t, closed)
		status := lifecycleReceive(t, results)
		if status != http.StatusOK && status != http.StatusServiceUnavailable {
			t.Fatalf("unexpected close race status=%d", status)
		}
		if (status == http.StatusOK) != (calls.Load() == 1) {
			t.Fatalf("close race status=%d calls=%d", status, calls.Load())
		}
		if err := g.WaitHandlers(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGatewayWaitHandlersTracksAdmissionInMemory(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	g := &StdioWorkerGateway{workerToken: "synthetic", closeForward: func() {}, admission: gatewayAdmissionFunc(func(context.Context, WorkerGatewayRequest) error {
		close(entered)
		select {
		case <-release:
		case <-time.After(5 * time.Second):
			return errors.New("admission fixture timed out")
		}
		return errors.New("synthetic denial")
	})}
	var calls atomic.Int32
	handler := g.requestHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }), make(chan struct{}, 1))
	response := make(chan int, 1)
	go func() {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(correlationRecorder{recorder}, gatewayLifecycleRequest(strings.NewReader("{}")))
		response <- recorder.Code
	}()
	lifecycleReceive(t, entered)
	g.Close()
	waitProbe := &gatewayWaitContext{Context: context.Background(), entered: make(chan struct{})}
	waiting := make(chan error, 1)
	go func() { waiting <- g.WaitHandlers(waitProbe) }()
	lifecycleReceive(t, waitProbe.entered)
	lifecycleObserveBlocked(t, waiting)
	close(release)
	if status := lifecycleReceive(t, response); status != http.StatusForbidden || calls.Load() != 0 {
		t.Fatalf("admission status=%d calls=%d", status, calls.Load())
	}
	if err := lifecycleReceive(t, waiting); err != nil {
		t.Fatal(err)
	}
}

func TestGatewayWaitHandlersRejectsUnavailableInputsInMemory(t *testing.T) {
	var missing *StdioWorkerGateway
	if missing.WaitHandlers(context.Background()) == nil {
		t.Fatal("nil gateway accepted")
	}
	g := &StdioWorkerGateway{closeForward: func() {}}
	g.Close()
	if g.WaitHandlers(nil) == nil || g.WaitHandlers(context.Background()) == nil {
		t.Fatal("nil context or untracked fixture accepted")
	}
}
