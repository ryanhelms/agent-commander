package privatestore

import (
	"context"
	"errors"
)

// ErrViewRevalidationPanic indicates that the post-callback guard panicked.
// It does not identify a particular repository or security record.
var ErrViewRevalidationPanic = errors.New("instance store view revalidation panicked")

// ViewError distinguishes failures after the callback was invoked. Revalidated
// is true only if the post-callback guard returned nil; it is a point-in-time
// observation, not authorization or a fence. Earlier failures carry no proof
// of revalidation; a dependency's top-level ViewError is nested to preserve
// that distinction. A trusted
// InstanceStore returns this as the top-level error after an invoked callback,
// including single-cause failures. Use a direct top-level type assertion to
// inspect revalidation; errors.As may find an unrelated nested ViewError and
// must not be used as evidence of this store's guard. Use errors.Is/As for
// the underlying causes rather than comparing their identities. These exported
// values are not proof when returned by an untrusted store implementation.
type ViewError struct {
	Callback     error
	Context      error
	Revalidation error
	Revalidated  bool
}

func (e *ViewError) Error() string {
	if e == nil {
		return "instance store view failed"
	}
	joined := errors.Join(e.Callback, e.Context, e.Revalidation)
	if joined == nil {
		return "instance store view failed"
	}
	return "instance store view failed: " + joined.Error()
}

func (e *ViewError) Unwrap() []error {
	if e == nil {
		return nil
	}
	causes := make([]error, 0, 3)
	for _, err := range []error{e.Callback, e.Context, e.Revalidation} {
		if err != nil {
			causes = append(causes, err)
		}
	}
	return causes
}

// ViewPanic preserves a callback panic and simultaneous cancellation or
// revalidation failure. When neither occurs, View re-panics the original
// value unchanged. Fatal runtime failures cannot be converted into returned
// errors; goroutine termination from a callback is unsupported and may become
// a ViewPanic instead of completing the termination. A callback can itself
// panic with a ViewPanic, so this panic type is not evidence of guard success.
type ViewPanic struct {
	Value        any
	Context      error
	Revalidation error
	Revalidated  bool
}

func (p *ViewPanic) Error() string { return "instance store view callback panicked" }

// Unwrap retains error-valued panic and guard/context causes for errors.Is/As.
// Non-error panic values remain available through Value.
func (p *ViewPanic) Unwrap() []error {
	if p == nil {
		return nil
	}
	causes := make([]error, 0, 3)
	if err, ok := p.Value.(error); ok && err != nil {
		causes = append(causes, err)
	}
	for _, err := range []error{p.Context, p.Revalidation} {
		if err != nil {
			causes = append(causes, err)
		}
	}
	return causes
}

// A dependency may itself return a ViewError. Keep it nested on pre-callback
// paths so a top-level *ViewError always represents this view's own guard.
type viewPreCallbackError struct{ cause error }

func (e *viewPreCallbackError) Error() string {
	return "instance store view pre-callback: " + e.cause.Error()
}
func (e *viewPreCallbackError) Unwrap() error { return e.cause }

func viewBeforeCallback(err error) error {
	if _, ok := err.(*ViewError); ok {
		return &viewPreCallbackError{cause: err}
	}
	return err
}

// runViewCallback executes while both store locks are held. Both supplied
// functions must be bounded and must not re-enter the store. Size bounds do
// not make filesystem calls or mutex waits interruptible.
func runViewCallback(ctx context.Context, callback, revalidate func() error) (result error) {
	completed := false
	defer func() {
		recovered := recover()
		guardErr := callViewRevalidation(revalidate)
		contextErr := ctx.Err()
		revalidated := guardErr == nil
		if !completed {
			if recovered == nil {
				// A legacy panic(nil) and Goexit are indistinguishable here;
				// neither may become an apparently successful view.
				panic(&ViewPanic{Value: nil, Context: contextErr, Revalidation: guardErr, Revalidated: revalidated})
			}
			if contextErr == nil && revalidated {
				panic(recovered)
			}
			panic(&ViewPanic{Value: recovered, Context: contextErr, Revalidation: guardErr, Revalidated: revalidated})
		}
		if result != nil || contextErr != nil || guardErr != nil {
			result = &ViewError{Callback: result, Context: contextErr, Revalidation: guardErr, Revalidated: revalidated}
		}
	}()
	result = callback()
	completed = true
	return result
}

func callViewRevalidation(revalidate func() error) (err error) {
	completed := false
	defer func() {
		_ = recover()
		if !completed {
			err = ErrViewRevalidationPanic
		}
	}()
	err = revalidate()
	completed = true
	return err
}
