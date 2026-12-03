//go:build darwin || linux

package privatestore

import (
	"context"
	"errors"
)

// View holds the instance-store and directory transaction locks while reading
// one bounded record and running a pure callback. A missing record is supplied
// as (nil, false). The callback must not re-enter this store; callers that
// acquire an evidence lock must take it after this policy-store lock. Callers
// must not publish a decision or result until View returns successfully.
//
// Context cancellation is checked before and after acquiring locks, after the
// read, and after the callback. A mutex wait itself is not interruptible. View
// revalidates the store, key and pending-transaction guard after the callback,
// including when the callback fails or the context is canceled. Filesystem
// operations are size-bounded but not time-bounded or interruptible here.
// Failures after the callback use ViewError rather than preserving error
// identity; use errors.Is/As. A callback panic triggers revalidation and may
// be represented by ViewPanic when accompanied by another failure. View does
// not authorize the caller or fence changes to external evidence.
func (s *InstanceStore) View(ctx context.Context, name string, maxBytes int64, view func([]byte, bool) error) error {
	if ctx == nil || view == nil {
		return errors.New("context and instance store view callback are required")
	}
	if err := ctx.Err(); err != nil {
		return viewBeforeCallback(err)
	}
	if s == nil {
		return errors.New("instance store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return viewBeforeCallback(err)
	}
	if s.dir == nil {
		return errors.New("instance store is closed")
	}
	if !validInstanceRecord(name, maxBytes) {
		return errors.New("invalid instance record or size")
	}
	s.dir.mu.Lock()
	defer s.dir.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return viewBeforeCallback(err)
	}
	if err := s.requireNoTransactionLocked(); err != nil {
		return viewBeforeCallback(err)
	}
	raw, exists, err := s.dir.readLocked(name, maxBytes)
	if err != nil {
		return viewBeforeCallback(err)
	}
	if err := ctx.Err(); err != nil {
		return viewBeforeCallback(err)
	}
	return runViewCallback(ctx, func() error { return view(raw, exists) }, s.requireNoTransactionLocked)
}
