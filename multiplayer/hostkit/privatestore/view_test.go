//go:build darwin || linux

package privatestore

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestInstanceStoreViewSerializesUpdates(t *testing.T) {
	_, _, store := transactionFixture(t)
	if err := setRecord(store, "old"); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	viewDone := make(chan error, 1)
	go func() {
		viewDone <- store.View(context.Background(), "policy", 32, func(raw []byte, exists bool) error {
			if !exists || string(raw) != "old" {
				return errors.New("unexpected snapshot")
			}
			close(started)
			<-release
			return nil
		})
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("view did not start")
	}
	attempted, updateDone := make(chan struct{}), make(chan error, 1)
	go func() { close(attempted); updateDone <- setRecord(store, "new") }()
	<-attempted
	select {
	case err := <-updateDone:
		t.Fatalf("update passed active view: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	if err := <-viewDone; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-updateDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("update stayed blocked")
	}
	raw, exists, err := store.ReadEntry("policy", 32)
	if err != nil || !exists || string(raw) != "new" {
		t.Fatalf("updated record %q, %t: %v", raw, exists, err)
	}
}

func TestInstanceStoreViewMissingErrorsAndCancellation(t *testing.T) {
	_, _, store := transactionFixture(t)
	if err := store.View(context.Background(), "missing", 32, func(raw []byte, exists bool) error {
		if raw != nil || exists {
			return errors.New("missing record was not distinguished")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	callbackErr := errors.New("callback refused")
	if err := store.View(context.Background(), "missing", 32, func([]byte, bool) error { return callbackErr }); !errors.Is(err, callbackErr) {
		t.Fatalf("callback error: %v", err)
	}
	if err := store.View(nil, "missing", 32, func([]byte, bool) error { return nil }); err == nil {
		t.Fatal("accepted nil context")
	}
	if err := store.View(context.Background(), "missing", 32, nil); err == nil {
		t.Fatal("accepted nil callback")
	}
	if err := store.View(context.Background(), "../invalid", 32, func([]byte, bool) error { return nil }); err == nil {
		t.Fatal("accepted invalid name")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := store.View(ctx, "missing", 32, func([]byte, bool) error { t.Fatal("called after cancellation"); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled: %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	if err := store.View(ctx, "missing", 32, func([]byte, bool) error { cancel(); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled in callback: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.View(context.Background(), "missing", 32, func([]byte, bool) error { return nil }); err == nil {
		t.Fatal("accepted closed store")
	}
}

func TestInstanceStoreViewCanceledWhileWaitingDoesNotCallBack(t *testing.T) {
	_, _, store := transactionFixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	first := make(chan error, 1)
	go func() {
		first <- store.View(context.Background(), "policy", 32, func([]byte, bool) error { close(started); <-release; return nil })
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first view did not start")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var called atomic.Bool
	second := make(chan error, 1)
	go func() {
		second <- store.View(ctx, "policy", 32, func([]byte, bool) error { called.Store(true); return nil })
	}()
	cancel()
	unblock()
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; !errors.Is(err, context.Canceled) || called.Load() {
		t.Fatalf("waiting view: %v called=%t", err, called.Load())
	}
}

func TestInstanceStoreViewRejectsPendingAndChangedState(t *testing.T) {
	t.Run("pending transaction", func(t *testing.T) {
		_, _, store := transactionFixture(t)
		if err := setRecord(store, "old"); err != nil {
			t.Fatal(err)
		}
		store.checkpoint = func(stage string) error {
			if stage == "record" {
				return errors.New("interrupted")
			}
			return nil
		}
		if err := setRecord(store, "new"); !errors.Is(err, ErrWriteUncertain) {
			t.Fatalf("write: %v", err)
		}
		called := false
		if err := store.View(context.Background(), "policy", 32, func([]byte, bool) error { called = true; return nil }); !errors.Is(err, ErrTransactionRecoveryRequired) || called {
			t.Fatalf("pending view: %v called=%t", err, called)
		}
	})
	t.Run("state replaced during callback", func(t *testing.T) {
		_, state, store := transactionFixture(t)
		err := store.View(context.Background(), "policy", 32, func([]byte, bool) error {
			// Simulate an external replacement while the snapshot is in use.
			if err := os.Rename(state, state+"-old"); err != nil {
				return err
			}
			return os.Mkdir(state, 0700)
		})
		if !errors.Is(err, ErrInstanceReplaced) {
			t.Fatalf("accepted replaced state: %v", err)
		}
	})
}
