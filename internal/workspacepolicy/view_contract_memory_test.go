package workspacepolicy

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"agentcommander.network/hostkit/privatestore"
	"agentcommander/internal/authorization"
)

type viewContractStore struct {
	*memoryPolicyStore
	invoke func(context.Context, func([]byte, bool) error, []byte) error
}

func (s *viewContractStore) View(ctx context.Context, _ string, _ int64, fn func([]byte, bool) error) error {
	return s.invoke(ctx, fn, s.raw)
}
func TestViewContractCancellationAndGuard(t *testing.T) {
	for _, badGuard := range []bool{false, true} {
		t.Run(map[bool]string{false: "guard passes", true: "guard fails"}[badGuard], func(t *testing.T) {
			c, p, r, source, req, _ := witnessFixture(t)
			if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			r.evidence = scriptedEvidenceSource(func(_ context.Context, _ PolicyVersion, callback func(LiveEvidence) error) error {
				cancel()
				return callback(source.current)
			})
			failure := errors.New("guard failure")
			p.store = &viewContractStore{memoryPolicyStore: p.store.(*memoryPolicyStore), invoke: func(ctx context.Context, fn func([]byte, bool) error, raw []byte) error {
				cb := fn(raw, true)
				v := &privatestore.ViewError{Callback: cb, Context: ctx.Err(), Revalidated: !badGuard}
				if badGuard {
					v.Revalidation = failure
				}
				return v
			}}
			got, err := c.Evaluate(ctx, r, req)
			if got.Outcome != authorization.Deny || !errors.Is(err, context.Canceled) {
				t.Fatalf("decision %v err %v", got, err)
			}
			if badGuard && !errors.Is(err, failure) {
				t.Fatalf("lost guard error: %v", err)
			}
			r.evidence = source
			// Replace the scripted store with the conforming fake for the next request.
			p.store = p.store.(*viewContractStore).memoryPolicyStore
			_, err = c.Evaluate(context.Background(), r, req)
			if badGuard && !errors.Is(err, ErrReconciliationRequired) {
				t.Fatalf("expected reconciliation: %v", err)
			}
			if !badGuard && err != nil {
				t.Fatalf("clean cancellation retired coordinator: %v", err)
			}
		})
	}
}
func TestViewContractUntrustedOutcomesRetire(t *testing.T) {
	for _, mode := range []string{"nested", "typed nil", "missing callback", "duplicate callback", "swallowed callback", "panic"} {
		t.Run(mode, func(t *testing.T) {
			c, p, r, _, req, _ := witnessFixture(t)
			if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
				t.Fatal(err)
			}
			base := p.store.(*memoryPolicyStore)
			p.store = &viewContractStore{memoryPolicyStore: base, invoke: func(ctx context.Context, fn func([]byte, bool) error, raw []byte) error {
				switch mode {
				case "nested":
					return errors.Join(errors.New("precheck"), &privatestore.ViewError{Revalidated: true})
				case "typed nil":
					var e *privatestore.ViewError
					return e
				case "missing callback":
					return nil
				case "duplicate callback":
					_ = fn(raw, true)
					_ = fn(raw, true)
					return nil
				case "swallowed callback":
					_ = fn(nil, false)
					return nil
				case "panic":
					panic("fixture")
				}
				return nil
			}}
			if mode == "panic" {
				func() {
					defer func() {
						if recover() == nil {
							t.Error("missing panic")
						}
					}()
					_, _ = c.Evaluate(context.Background(), r, req)
				}()
			} else {
				if d, err := c.Evaluate(context.Background(), r, req); err == nil || d.Outcome != authorization.Deny {
					t.Fatalf("accepted %s: %v %v", mode, d, err)
				}
			}
			p.store = base
			if _, err := c.Evaluate(context.Background(), r, req); !errors.Is(err, ErrReconciliationRequired) {
				t.Fatalf("not retired after %s: %v", mode, err)
			}
		})
	}
}
func TestViewContractPreservesCallbackAndSourceFailure(t *testing.T) {
	p, _, req := runtimeFixture(t)
	sourceErr := errors.New("independent source failure")
	source := scriptedEvidenceSource(func(ctx context.Context, _ PolicyVersion, fn func(LiveEvidence) error) error {
		cancelCtx, cancel := context.WithCancel(ctx)
		cancel()
		_ = cancelCtx
		callbackErr := fn(LiveEvidence{})
		return errors.Join(callbackErr, sourceErr)
	})
	r, err := NewRuntime(p, source)
	if err != nil {
		t.Fatal(err)
	}
	d, err := r.Evaluate(context.Background(), req)
	if d.Outcome != authorization.Deny || !errors.Is(err, sourceErr) || !errors.Is(err, authorization.ErrStaleRevision) {
		t.Fatalf("lost causes: %v %v", d, err)
	}
}

type viewIncomparableError struct{ value any }

func (viewIncomparableError) Error() string { return "uncomparable failure" }

func TestViewContractUncomparableSourceError(t *testing.T) {
	p, _, req := runtimeFixture(t)
	source := scriptedEvidenceSource(func(context.Context, PolicyVersion, func(LiveEvidence) error) error {
		return viewIncomparableError{value: []int{1}}
	})
	r, err := NewRuntime(p, source)
	if err != nil {
		t.Fatal(err)
	}
	d, err := r.Evaluate(context.Background(), req)
	if d.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrUnavailable) {
		t.Fatalf("unexpected result: %v %v", d, err)
	}
}

func TestViewContractGoexitRetiresCoordinator(t *testing.T) {
	c, p, r, _, req, _ := witnessFixture(t)
	if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	base := p.store.(*memoryPolicyStore)
	p.store = &viewContractStore{memoryPolicyStore: base, invoke: func(context.Context, func([]byte, bool) error, []byte) error { runtime.Goexit(); return nil }}
	done := make(chan struct{})
	go func() { defer close(done); _, _ = c.Evaluate(context.Background(), r, req) }()
	<-done
	p.store = base
	if _, err := c.Evaluate(context.Background(), r, req); !errors.Is(err, ErrReconciliationRequired) {
		t.Fatalf("not retired after Goexit: %v", err)
	}
}

type versionReadStore struct {
	*memoryPolicyStore
	onRead func()
}

func (s *versionReadStore) ReadEntry(name string, max int64) ([]byte, bool, error) {
	s.onRead()
	return s.memoryPolicyStore.ReadEntry(name, max)
}
func TestViewContractVersionReadPanicAndGoexit(t *testing.T) {
	for _, mode := range []string{"panic", "goexit"} {
		t.Run(mode, func(t *testing.T) {
			c, p, r, _, req, _ := witnessFixture(t)
			if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
				t.Fatal(err)
			}
			req.ExpectedRevision = "1"
			base := p.store.(*memoryPolicyStore)
			p.store = &versionReadStore{memoryPolicyStore: base, onRead: func() {
				if mode == "panic" {
					panic("version fixture")
				}
				runtime.Goexit()
			}}
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer func() {
					if mode == "panic" && recover() == nil {
						t.Error("missing panic")
					}
				}()
				_, _ = c.Evaluate(context.Background(), r, req)
			}()
			<-done
			p.store = base
			if _, err := c.Evaluate(context.Background(), r, req); !errors.Is(err, ErrReconciliationRequired) {
				t.Fatalf("read failure did not retire coordinator: %v", err)
			}
		})
	}
}
func TestViewContractCancellationBeforeViewKeepsReady(t *testing.T) {
	c, p, r, _, req, _ := witnessFixture(t)
	if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	req.ExpectedRevision = "1"
	ctx, cancel := context.WithCancel(context.Background())
	base := p.store.(*memoryPolicyStore)
	p.store = &versionReadStore{memoryPolicyStore: base, onRead: cancel}
	if d, err := c.Evaluate(ctx, r, req); d.Outcome != authorization.Deny || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v %v", d, err)
	}
	p.store = base
	if _, err := c.Evaluate(context.Background(), r, req); err != nil {
		t.Fatalf("clean cancellation retired coordinator: %v", err)
	}
}

func TestViewContractSourceCancellationIsUncertain(t *testing.T) {
	c, _, r, source, req, _ := witnessFixture(t)
	if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.evidence = scriptedEvidenceSource(func(context.Context, PolicyVersion, func(LiveEvidence) error) error {
		// An independently canceled source and the request use the same sentinel.
		cancel()
		return context.Canceled
	})
	if d, err := c.Evaluate(ctx, r, req); d.Outcome != authorization.Deny || !errors.Is(err, context.Canceled) || !errors.Is(err, authorization.ErrUnavailable) {
		t.Fatalf("source cancellation: %v %v", d, err)
	}
	r.evidence = source
	if _, err := c.Evaluate(context.Background(), r, req); !errors.Is(err, ErrReconciliationRequired) {
		t.Fatalf("uncertain source did not retire coordinator: %v", err)
	}
}

func TestViewContractCancellationAfterSuccessfulView(t *testing.T) {
	c, p, r, _, req, _ := witnessFixture(t)
	if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	base := p.store.(*memoryPolicyStore)
	p.store = &viewContractStore{memoryPolicyStore: base, invoke: func(ctx context.Context, fn func([]byte, bool) error, raw []byte) error {
		err := fn(raw, true)
		if err != nil {
			return &privatestore.ViewError{Callback: err, Revalidated: true}
		}
		cancel()
		return nil
	}}
	if d, err := c.Evaluate(ctx, r, req); d.Outcome != authorization.Deny || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v %v", d, err)
	}
	p.store = base
	if _, err := c.Evaluate(context.Background(), r, req); err != nil {
		t.Fatalf("successful view cancellation retired coordinator: %v", err)
	}
}
