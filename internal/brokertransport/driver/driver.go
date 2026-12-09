// Package driver bounds a diagnostic transport's caller and closes its session.
// Its result is never an authorization decision.
package driver

import (
	"context"
	"errors"
	"time"
)

var ErrUnavailable = errors.New("broker diagnostic unavailable")

func contextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return errors.Join(err, context.Cause(ctx))
	}
	return nil
}

// Inspect the initiating context directly: propagation to a derived context
// can lag behind parent cancellation. Cancellation after this check can still
// race a diagnostic result; the result is not an authority decision.
func currentError(parent, bounded context.Context) error {
	if err := contextError(parent); err != nil {
		return err
	}
	return contextError(bounded)
}

func resultError(parent, bounded context.Context, result error) error {
	if err := currentError(parent, bounded); err != nil {
		return err
	}
	return result
}

// A slot stays occupied for the entire native lifecycle, including cleanup.
// A permanently blocked start, wait or close therefore reduces capacity rather
// than allowing an unlimited number of abandoned goroutines.
const lifecycleLimit = 4

var lifecycles = make(chan struct{}, lifecycleLimit)

// Session.Wait must return within the requested interval. Outcome is 0 while
// pending, 1 on success, and any other value on failure. Close must be safe
// after a single start and must not re-enter Run.
type Session interface {
	Wait(time.Duration) int
	Close()
}

// Run bounds its caller, even when native start, wait or close stalls. It
// fails closed when all lifecycle slots are occupied. Native operations cannot
// be forcibly interrupted; a session that eventually starts after cancellation
// is closed in the background without being published.
func Run(ctx context.Context, start func() Session) error {
	if ctx == nil || start == nil {
		return ErrUnavailable
	}
	if err := contextError(ctx); err != nil {
		return err
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return run(parent, ctx, start)
}

func run(parent, ctx context.Context, start func() Session) error {
	if err := currentError(parent, ctx); err != nil {
		return err
	}
	select {
	case lifecycles <- struct{}{}:
	default:
		if err := currentError(parent, ctx); err != nil {
			return err
		}
		return ErrUnavailable
	}
	result := make(chan error, 1)
	go func() {
		defer func() { <-lifecycles }()
		session := start()
		if session == nil {
			result <- ErrUnavailable
			return
		}
		defer session.Close()
		for {
			if err := currentError(parent, ctx); err != nil {
				result <- err
				return
			}
			outcome := session.Wait(20 * time.Millisecond)
			if err := currentError(parent, ctx); err != nil {
				result <- err
				return
			}
			if outcome == 1 {
				result <- nil
				return
			}
			if outcome != 0 {
				result <- ErrUnavailable
				return
			}
		}
	}()
	select {
	case err := <-result:
		return resultError(parent, ctx, err)
	case <-parent.Done():
		return contextError(parent)
	case <-ctx.Done():
		return currentError(parent, ctx)
	}
}
