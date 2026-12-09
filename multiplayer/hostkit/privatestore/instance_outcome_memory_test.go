//go:build darwin || linux

package privatestore

import (
	"errors"
	"testing"
)

type syntheticOutcomeError struct{}

func (*syntheticOutcomeError) Error() string { return "synthetic store failure" }

// These fakes exercise the production wrapper's order and returned errors;
// they do not simulate storage, locks, durable writes, or cleanup.
func TestInstanceStoreMutationOutcomeMemory(t *testing.T) {
	independent := &syntheticOutcomeError{}
	for _, tc := range []struct {
		name       string
		prepareErr error
		finishErr  error
		finishRuns bool
	}{
		{"success", nil, nil, true},
		{"busy before return", ErrStoreBusy, nil, false},
		{"already initialized", ErrInstanceStoreInitialized, nil, false},
		{"pending recovery", ErrInstanceStoreRecoveryRequired, nil, false},
		{"uncertain write and independent error", errors.Join(ErrWriteUncertain, independent), nil, false},
		{"final constructor busy", nil, ErrStoreBusy, true},
		{"final constructor independent error", nil, independent, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			directory := &Directory{}
			wantStore := &InstanceStore{}
			prepares, finishes := 0, 0
			store, err := instanceStoreMutationOutcome(func() (*Directory, error) {
				prepares++
				if tc.prepareErr != nil {
					return nil, tc.prepareErr
				}
				return directory, nil
			}, func(got *Directory) (*InstanceStore, error) {
				finishes++
				if got != directory {
					t.Fatal("final constructor received a different directory")
				}
				if tc.finishErr != nil {
					return nil, tc.finishErr
				}
				return wantStore, nil
			})
			if prepares != 1 || (finishes == 1) != tc.finishRuns || finishes > 1 {
				t.Fatalf("unexpected callback counts: prepare=%d finish=%d", prepares, finishes)
			}
			cause := tc.prepareErr
			if cause == nil {
				cause = tc.finishErr
			}
			if cause == nil {
				if err != nil || store != wantStore {
					t.Fatalf("successful result lost: store=%v err=%v", store, err)
				}
				return
			}
			if store != nil || !errors.Is(err, ErrInstanceStoreOutcomeUncertain) || !errors.Is(err, cause) {
				t.Fatalf("failure was not marked with its cause: store=%v err=%v", store, err)
			}
			if errors.Is(cause, ErrWriteUncertain) && !errors.Is(err, ErrWriteUncertain) {
				t.Fatal("uncertain write cause was lost")
			}
			if errors.Is(cause, independent) {
				var got *syntheticOutcomeError
				if !errors.As(err, &got) || got != independent {
					t.Fatal("independent typed cause was lost")
				}
			}
		})
	}
}
