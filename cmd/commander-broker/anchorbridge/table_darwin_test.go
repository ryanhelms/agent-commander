//go:build darwin && cgo

package main

import (
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"agentcommander.network/hostkit/privatestore"
)

type fakeAnchor struct {
	validations   int
	closes        int
	err           error
	started       chan struct{}
	release       chan struct{}
	panicValidate bool
	panicClose    bool
}

func (f *fakeAnchor) Validate() error {
	f.validations++
	if f.panicValidate {
		panic("synthetic validate panic")
	}
	if f.started != nil {
		close(f.started)
		<-f.release
	}
	return f.err
}

func (f *fakeAnchor) Close() error {
	f.closes++
	if f.panicClose {
		panic("synthetic close panic")
	}
	return f.err
}

func TestAnchorTableLifecycleInMemory(t *testing.T) {
	first, second := &fakeAnchor{}, &fakeAnchor{}
	created := 0
	table := newAnchorTable(func() (anchor, error) {
		created++
		if created == 1 {
			return first, nil
		}
		return second, nil
	})
	id, err := table.open()
	if err != nil || id == 0 || table.validate(id) != nil || first.validations != 1 {
		t.Fatal("first anchor unavailable")
	}
	if err := table.close(id); err != nil || first.closes != 1 {
		t.Fatal("first anchor did not close")
	}
	if !errors.Is(table.close(id), errInvalidHandle) || !errors.Is(table.validate(id), errInvalidHandle) {
		t.Fatal("stale handle was accepted")
	}
	other, err := table.open()
	if err != nil || other == id || other == 0 || table.validate(other) != nil || second.validations != 1 {
		t.Fatal("next anchor reused an earlier handle")
	}
	second.err = errors.New("synthetic close failure")
	if table.close(other) == nil || !errors.Is(table.validate(other), errInvalidHandle) || second.closes != 1 {
		t.Fatal("failed close did not retire the handle")
	}
}

func TestAnchorTableConcurrentCloseWaitsForValidateInMemory(t *testing.T) {
	fake := &fakeAnchor{started: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(fake.release) })
	table := newAnchorTable(func() (anchor, error) { return fake, nil })
	id, err := table.open()
	if err != nil {
		t.Fatal(err)
	}
	validated, closed := make(chan error, 1), make(chan error, 1)
	go func() { validated <- table.validate(id) }()
	select {
	case <-fake.started:
	case <-time.After(2 * time.Second):
		t.Fatal("validation did not begin")
	}
	if table.mu.TryLock() {
		table.mu.Unlock()
		t.Fatal("validation did not hold the lifecycle lock")
	}
	go func() { closed <- table.close(id) }()
	select {
	case err := <-closed:
		t.Fatalf("close returned during validation: %v", err)
	default:
	}
	releaseOnce.Do(func() { close(fake.release) })
	select {
	case err := <-validated:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("validation did not finish")
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("close did not finish")
	}
	if fake.validations != 1 || fake.closes != 1 || !errors.Is(table.validate(id), errInvalidHandle) {
		t.Fatal("invalid lifecycle after close")
	}
}

func TestAnchorTablePanicsRetireHandlesInMemory(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		validatePanic, closePanic bool
	}{
		{"validate panic", true, false},
		{"validate and close panic", true, true},
		{"close panic", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeAnchor{panicValidate: tc.validatePanic, panicClose: tc.closePanic}
			table := newAnchorTable(func() (anchor, error) { return fake, nil })
			id, err := table.open()
			if err != nil {
				t.Fatal(err)
			}
			if tc.validatePanic {
				err = table.validate(id)
			} else {
				err = table.close(id)
			}
			if !errors.Is(err, privatestore.ErrBrokerAnchorUnavailable) || fake.closes != 1 ||
				!errors.Is(table.validate(id), errInvalidHandle) || !errors.Is(table.close(id), errInvalidHandle) {
				t.Fatal("panic did not retire and close the handle exactly once")
			}
		})
	}
}

func TestAnchorTableValidationFailureCannotReviveHandleInMemory(t *testing.T) {
	fake := &fakeAnchor{err: errors.New("synthetic replacement")}
	table := newAnchorTable(func() (anchor, error) { return fake, nil })
	id, err := table.open()
	if err != nil {
		t.Fatal(err)
	}
	if err := table.validate(id); !errors.Is(err, privatestore.ErrBrokerAnchorUnavailable) || fake.closes != 1 {
		t.Fatal("validation failure did not retire the handle")
	}
	fake.err = nil
	if !errors.Is(table.validate(id), errInvalidHandle) || !errors.Is(table.close(id), errInvalidHandle) || fake.validations != 1 || fake.closes != 1 {
		t.Fatal("retired handle revived after the error cleared")
	}
}

func TestAnchorTableRejectsBadOpenerInMemory(t *testing.T) {
	var typedNil *fakeAnchor
	table := newAnchorTable(func() (anchor, error) { return typedNil, nil })
	if id, err := table.open(); id != 0 || !errors.Is(err, privatestore.ErrBrokerAnchorUnavailable) {
		t.Fatal("typed-nil anchor was accepted")
	}
	partial := &fakeAnchor{}
	sentinel := errors.New("synthetic open failure")
	table = newAnchorTable(func() (anchor, error) { return partial, sentinel })
	if id, err := table.open(); id != 0 || !errors.Is(err, sentinel) || partial.closes != 1 {
		t.Fatal("partial open was not closed")
	}
	partial = &fakeAnchor{panicClose: true}
	table = newAnchorTable(func() (anchor, error) { return partial, sentinel })
	if id, err := table.open(); id != 0 || !errors.Is(err, privatestore.ErrBrokerAnchorUnavailable) || partial.closes != 1 {
		t.Fatal("partial open with uncertain close was not unavailable")
	}
}

func TestAnchorTableConcurrentValidationInMemory(t *testing.T) {
	fake := &fakeAnchor{}
	table := newAnchorTable(func() (anchor, error) { return fake, nil })
	id, err := table.open()
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	errorsSeen := make(chan error, 32)
	for i := 0; i < cap(errorsSeen); i++ {
		group.Add(1)
		go func() { defer group.Done(); errorsSeen <- table.validate(id) }()
	}
	group.Wait()
	close(errorsSeen)
	for err := range errorsSeen {
		if err != nil {
			t.Fatal(err)
		}
	}
	if fake.validations != 32 {
		t.Fatal("lost a validation")
	}
}

func TestAnchorTableLimitsAndStatusesInMemory(t *testing.T) {
	table := newAnchorTable(func() (anchor, error) { return &fakeAnchor{}, nil })
	for i := 0; i < maxAnchors; i++ {
		if _, err := table.open(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := table.open(); !errors.Is(err, privatestore.ErrBrokerAnchorUnavailable) {
		t.Fatal("anchor cap was not enforced")
	}
	exhausted := newAnchorTable(func() (anchor, error) { return &fakeAnchor{}, nil })
	exhausted.next = math.MaxUint64
	if _, err := exhausted.open(); !errors.Is(err, privatestore.ErrBrokerAnchorUnavailable) {
		t.Fatal("exhausted handle space was reused")
	}
	if bridgeStatus(nil) != statusOK || bridgeStatus(errInvalidHandle) != statusInvalid ||
		bridgeStatus(privatestore.ErrBrokerAnchorUnsupported) != statusUnsupported ||
		bridgeStatus(errors.New("private detail")) != statusUnavailable {
		t.Fatal("unexpected bridge status")
	}
}

// Invalid inputs must fail before attempting a native anchor open.
func TestAnchorBridgeRejectsInvalidInputInMemory(t *testing.T) {
	if ACBrokerAnchorOpen(nil) != statusInvalid || ACBrokerAnchorValidate(0) != statusInvalid || ACBrokerAnchorClose(0) != statusInvalid {
		t.Fatal("invalid C ABI input was not rejected")
	}
}
