package privatestore

import (
	"context"
	"errors"
	"testing"
)

func TestViewCallbackReportsAllFailuresInMemory(t *testing.T) {
	callbackErr := errors.New("callback failure")
	guardErr := errors.New("guard failure")
	for _, tc := range []struct {
		name                         string
		callback, cancel, guardError bool
	}{
		{"success", false, false, false},
		{"callback", true, false, false},
		{"cancellation", false, true, false},
		{"guard", false, false, true},
		{"callback and cancellation", true, true, false},
		{"all failures", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			checks := 0
			err := runViewCallback(ctx, func() error {
				if tc.cancel {
					cancel()
				}
				if tc.callback {
					return callbackErr
				}
				return nil
			}, func() error {
				checks++
				if tc.guardError {
					return guardErr
				}
				return nil
			})
			if checks != 1 {
				t.Fatal("post-callback guard was not called exactly once")
			}
			if !tc.callback && !tc.cancel && !tc.guardError {
				if err != nil {
					t.Fatalf("success: %v", err)
				}
				return
			}
			failure, ok := err.(*ViewError)
			if !ok || failure.Revalidated == tc.guardError ||
				errors.Is(err, callbackErr) != tc.callback ||
				errors.Is(err, context.Canceled) != tc.cancel ||
				errors.Is(err, guardErr) != tc.guardError {
				t.Fatalf("unexpected structured failure: %+v", err)
			}
		})
	}
}

func TestViewCallbackGuardPanicFailsClosedInMemory(t *testing.T) {
	err := runViewCallback(context.Background(), func() error { return nil }, func() error {
		panic("synthetic guard panic")
	})
	failure, ok := err.(*ViewError)
	if !ok || failure.Revalidated || !errors.Is(err, ErrViewRevalidationPanic) {
		t.Fatalf("guard panic was not reported: %+v", err)
	}
}

func TestViewCallbackPanicPreservesGuardEvidenceInMemory(t *testing.T) {
	sentinel := errors.New("callback panic")
	guardErr := errors.New("guard failure")
	for _, tc := range []struct {
		name         string
		cancel, fail bool
	}{
		{"original", false, false},
		{"canceled", true, false},
		{"guard failed", false, true},
		{"both", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			checks := 0
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				_ = runViewCallback(ctx, func() error {
					if tc.cancel {
						cancel()
					}
					panic(sentinel)
				}, func() error {
					checks++
					if tc.fail {
						return guardErr
					}
					return nil
				})
			}()
			if checks != 1 {
				t.Fatal("guard was skipped after panic")
			}
			if !tc.cancel && !tc.fail {
				value, ok := recovered.(error)
				if !ok || !errors.Is(value, sentinel) {
					t.Fatal("original panic was not preserved")
				}
				return
			}
			failure, ok := recovered.(*ViewPanic)
			if !ok {
				t.Fatalf("unexpected panic: %+v", recovered)
			}
			value, ok := failure.Value.(error)
			if !ok || !errors.Is(value, sentinel) || !errors.Is(failure, sentinel) || failure.Revalidated == tc.fail ||
				errors.Is(failure, context.Canceled) != tc.cancel || errors.Is(failure, guardErr) != tc.fail {
				t.Fatalf("panic lost context or guard failure: %+v", recovered)
			}
		})
	}
}

func TestViewErrorRetainsNestedCauseWithoutTrustingItInMemory(t *testing.T) {
	inner := &ViewError{Callback: errors.New("nested"), Revalidated: true}
	guardErr := errors.New("actual guard failure")
	err := runViewCallback(context.Background(), func() error { return inner }, func() error { return guardErr })
	outer, ok := err.(*ViewError)
	if !ok || outer.Revalidated || !errors.Is(err, guardErr) || !errors.Is(err, inner.Callback) {
		t.Fatal("nested callback error obscured actual revalidation")
	}
}

func TestPreCallbackViewErrorCannotImpersonateGuardInMemory(t *testing.T) {
	inner := &ViewError{Callback: errors.New("dependency failure"), Revalidated: true}
	err := viewBeforeCallback(inner)
	if _, ok := err.(*ViewError); ok || !errors.Is(err, inner) {
		t.Fatal("pre-callback dependency impersonated the view's own guard")
	}
	ordinary := errors.New("ordinary pre-callback failure")
	if !errors.Is(viewBeforeCallback(ordinary), ordinary) {
		t.Fatal("ordinary pre-callback identity changed")
	}
}
