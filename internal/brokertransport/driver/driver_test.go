package driver

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type fakeSession struct {
	outcome int
	closed  atomic.Int32
}

func (s *fakeSession) Wait(time.Duration) int { return s.outcome }
func (s *fakeSession) Close()                 { s.closed.Add(1) }

func TestRunOutcomeAndClose(t *testing.T) {
	for _, outcome := range []int{1, 2} {
		s := &fakeSession{outcome: outcome}
		err := Run(context.Background(), func() Session { return s })
		if (outcome == 1 && err != nil) || (outcome != 1 && !errors.Is(err, ErrUnavailable)) {
			t.Fatalf("outcome %d: %v, closes %d", outcome, err, s.closed.Load())
		}
		deadline := time.Now().Add(time.Second)
		for s.closed.Load() != 1 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if s.closed.Load() != 1 {
			t.Fatal("session not closed")
		}
	}
	if !errors.Is(Run(context.Background(), func() Session { return nil }), ErrUnavailable) {
		t.Fatal("nil session accepted")
	}
}

func TestCancelDuringStartEventuallyCloses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	entered, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s := &closeSignalSession{closed: closed}
	done := make(chan error, 1)
	go func() { done <- Run(ctx, func() Session { close(entered); <-release; return s }) }()
	<-entered
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("caller did not cancel")
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("late session not closed")
	}
}

func TestAlreadyCanceledDoesNotStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := false
	err := Run(ctx, func() Session { started = true; return nil })
	if !errors.Is(err, context.Canceled) || started {
		t.Fatalf("canceled startup: %v, started %v", err, started)
	}
}

type closeSignalSession struct{ closed chan struct{} }

func (*closeSignalSession) Wait(time.Duration) int { return 0 }
func (s *closeSignalSession) Close()               { close(s.closed) }

type waitingSession struct {
	entered chan struct{}
	closed  chan struct{}
	once    atomic.Bool
}

func (s *waitingSession) Wait(d time.Duration) int {
	if s.once.CompareAndSwap(false, true) {
		close(s.entered)
	}
	time.Sleep(d)
	return 0
}
func (s *waitingSession) Close() { close(s.closed) }

func TestCancelPendingSessionCloses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &waitingSession{entered: make(chan struct{}), closed: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- Run(ctx, func() Session { return s }) }()
	<-s.entered
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("pending session did not cancel")
	}
	select {
	case <-s.closed:
	case <-time.After(time.Second):
		t.Fatal("pending session not closed")
	}
}

func waitEmpty(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for len(lifecycles) != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(lifecycles) != 0 {
		t.Fatal("lifecycle slots not released")
	}
}

func TestStalledStartRetainsBoundedSlot(t *testing.T) {
	waitEmpty(t)
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	for i := 0; i < lifecycleLimit; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		entered := make(chan struct{})
		done := make(chan error, 1)
		go func() { done <- Run(ctx, func() Session { close(entered); <-release; return nil }) }()
		<-entered
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	}
	for i := 0; i < 10; i++ {
		called := false
		if err := Run(context.Background(), func() Session { called = true; return nil }); !errors.Is(err, ErrUnavailable) || called {
			t.Fatalf("saturated startup: %v, called=%v", err, called)
		}
	}
	close(release)
	waitEmpty(t)
}

type blockedClose struct {
	entered chan struct{}
	release <-chan struct{}
}

func (*blockedClose) Wait(time.Duration) int { return 1 }
func (s *blockedClose) Close()               { close(s.entered); <-s.release }

func TestStalledCloseDoesNotBlockCallerOrReleaseCapacity(t *testing.T) {
	waitEmpty(t)
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	for i := 0; i < lifecycleLimit; i++ {
		s := &blockedClose{entered: make(chan struct{}), release: release}
		done := make(chan error, 1)
		go func() { done <- Run(context.Background(), func() Session { return s }) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("caller blocked on close")
		}
		select {
		case <-s.entered:
		case <-time.After(time.Second):
			t.Fatal("close not entered")
		}
	}
	called := false
	if err := Run(context.Background(), func() Session { called = true; return nil }); !errors.Is(err, ErrUnavailable) || called {
		t.Fatalf("saturated close: %v, called=%v", err, called)
	}
	close(release)
	waitEmpty(t)
}

func TestCanceledNilStartPreservesCause(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cause := errors.New("synthetic revocation")
	entered := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- Run(ctx, func() Session { close(entered); <-ctx.Done(); return nil }) }()
	<-entered
	cancel(cause)
	err := <-done
	if !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
		t.Fatalf("lost cancellation: %v", err)
	}
	waitEmpty(t)
}

func TestCanceledNilStartWithDelayedPropagation(t *testing.T) {
	parent, cancel := context.WithCancelCause(context.Background())
	cause := errors.New("synthetic revocation")
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- run(parent, context.Background(), func() Session { close(entered); <-release; return nil })
	}()
	<-entered
	cancel(cause)
	close(release) // The nil result can only be published after parent cancellation.
	err := <-done
	if !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
		t.Fatalf("lost cancellation: %v", err)
	}
	waitEmpty(t)
}

// The bounded context deliberately does not inherit the parent's cancellation,
// simulating delayed propagation rather than relying on scheduler timing.
func TestParentCancellationWinsPublishedResults(t *testing.T) {
	parent, cancel := context.WithCancelCause(context.Background())
	cause := errors.New("synthetic revocation")
	cancel(cause)
	for _, result := range []error{nil, ErrUnavailable} {
		err := resultError(parent, context.Background(), result)
		if !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
			t.Fatalf("parent cancellation lost for %v: %v", result, err)
		}
	}
}

type stalledWait struct {
	entered chan struct{}
	release <-chan struct{}
}

func (s *stalledWait) Wait(time.Duration) int { close(s.entered); <-s.release; return 1 }
func (*stalledWait) Close()                   {}

func TestStalledWaitRetainsBoundedSlot(t *testing.T) {
	waitEmpty(t)
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	for i := 0; i < lifecycleLimit; i++ {
		parent, cancel := context.WithCancelCause(context.Background())
		cause := errors.New("synthetic revocation")
		s := &stalledWait{entered: make(chan struct{}), release: release}
		done := make(chan error, 1)
		// An independent bounded context makes the propagation gap deterministic.
		go func() { done <- run(parent, context.Background(), func() Session { return s }) }()
		<-s.entered
		cancel(cause)
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
				t.Fatalf("cancel: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("caller blocked on wait")
		}
	}
	called := false
	if err := Run(context.Background(), func() Session { called = true; return nil }); !errors.Is(err, ErrUnavailable) || called {
		t.Fatalf("saturated wait: %v, called=%v", err, called)
	}
	close(release)
	waitEmpty(t)
}
