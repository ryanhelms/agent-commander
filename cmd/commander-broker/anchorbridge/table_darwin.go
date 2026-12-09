//go:build darwin && cgo

// Command anchorbridge is an unwired c-archive prerequisite for the broker.
// Its handles identify process-local objects only; they grant no authority.
package main

import (
	"errors"
	"math"
	"reflect"
	"sync"

	"agentcommander.network/hostkit/privatestore"
)

const maxAnchors = 32

var errInvalidHandle = errors.New("invalid anchor handle")

type anchor interface {
	Validate() error
	Close() error
}

// anchorTable serializes native operations and retains each Go-owned anchor
// until close or a validation failure. A stalled filesystem operation can
// stall other bridge calls; no caller deadline or OS isolation is claimed.
// Open callbacks must not re-enter the table. Handles are never reused.
type anchorTable struct {
	mu     sync.Mutex
	items  map[uint64]anchor
	next   uint64
	opener func() (anchor, error)
}

func newAnchorTable(opener func() (anchor, error)) *anchorTable {
	return &anchorTable{items: make(map[uint64]anchor), opener: opener}
}

func (t *anchorTable) open() (uint64, error) {
	if t == nil {
		return 0, privatestore.ErrBrokerAnchorUnavailable
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.opener == nil || len(t.items) >= maxAnchors || t.next == math.MaxUint64 {
		return 0, privatestore.ErrBrokerAnchorUnavailable
	}
	a, err := t.opener()
	if err != nil {
		if !nilAnchor(a) {
			if safeClose(a) != nil {
				return 0, privatestore.ErrBrokerAnchorUnavailable
			}
		}
		return 0, err
	}
	if nilAnchor(a) {
		return 0, privatestore.ErrBrokerAnchorUnavailable
	}
	t.next++
	t.items[t.next] = a
	return t.next, nil
}

func (t *anchorTable) validate(id uint64) (err error) {
	if t == nil {
		return errInvalidHandle
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.items[id]
	if id == 0 || a == nil {
		return errInvalidHandle
	}
	defer func() {
		if recover() != nil {
			delete(t.items, id)
			_ = safeClose(a)
			err = privatestore.ErrBrokerAnchorUnavailable
		}
	}()
	if err := a.Validate(); err != nil {
		delete(t.items, id)
		_ = safeClose(a)
		return privatestore.ErrBrokerAnchorUnavailable
	}
	return nil
}

func (t *anchorTable) close(id uint64) error {
	if t == nil {
		return errInvalidHandle
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.items[id]
	if id == 0 || a == nil {
		return errInvalidHandle
	}
	// The handle is retired even if Close reports an error; never silently
	// reuse it or let callers mistake a possibly closed anchor for live state.
	delete(t.items, id)
	return safeClose(a)
}

// A closer may panic or fail after partially closing. The handle remains
// retired, and the ABI exposes only unavailable rather than retrying it.
func safeClose(a anchor) (err error) {
	defer func() {
		if recover() != nil {
			err = privatestore.ErrBrokerAnchorUnavailable
		}
	}()
	return a.Close()
}

func nilAnchor(a anchor) bool {
	if a == nil {
		return true
	}
	v := reflect.ValueOf(a)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}

func openNativeAnchor() (anchor, error) {
	a, err := privatestore.OpenBrokerAnchor()
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, privatestore.ErrBrokerAnchorUnavailable
	}
	return a, nil
}
