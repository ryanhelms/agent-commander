package service

import (
	"errors"
	"testing"
)

type migrationCloseOperationError struct{}

func (*migrationCloseOperationError) Error() string { return "synthetic operation failure" }

type migrationCloseError struct{}

func (*migrationCloseError) Error() string { return "synthetic close failure" }

type migrationMemoryCloser struct {
	calls int
	err   error
}

func (c *migrationMemoryCloser) Close() error {
	c.calls++
	return c.err
}

// These fakes exercise error and ownership handling only; they do not open a
// legacy directory or prove operating-system close or storage behavior.
func TestMigrationCloseSourceMemory(t *testing.T) {
	operationErr := &migrationCloseOperationError{}
	closeErr := &migrationCloseError{}
	for _, tc := range []struct {
		name      string
		operation error
		close     error
	}{
		{"success", nil, nil},
		{"early operation failure", operationErr, nil},
		{"close failure", nil, closeErr},
		{"operation and close failure", operationErr, closeErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			closer := &migrationMemoryCloser{err: tc.close}
			run := func() (result error) {
				defer closeLegacySource(&result, closer)
				return tc.operation
			}
			err := run()
			if closer.calls != 1 {
				t.Fatalf("source closed %d times, want once", closer.calls)
			}
			if tc.operation == nil && tc.close == nil && err != nil {
				t.Fatalf("success changed: %v", err)
			}
			if tc.operation != nil && !errors.Is(err, tc.operation) || tc.close != nil && !errors.Is(err, tc.close) {
				t.Fatalf("operation or close error lost: %v", err)
			}
			if tc.close == nil && err != tc.operation || tc.operation == nil && err != tc.close {
				t.Fatal("sole error identity changed")
			}
			if tc.operation != nil {
				var got *migrationCloseOperationError
				if !errors.As(err, &got) || got != operationErr {
					t.Fatal("typed operation cause was lost")
				}
			}
			if tc.close != nil {
				var got *migrationCloseError
				if !errors.As(err, &got) || got != closeErr {
					t.Fatal("typed close cause was lost")
				}
			}
		})
	}
}

func TestMigrationClosePairMemory(t *testing.T) {
	operationErr := &migrationCloseOperationError{}
	closeErr := &migrationCloseError{}
	valid := LegacyStatePairStatus{WorkspaceSectionPresent: true, CrossReferences: LegacyCrossReferencesResolved}
	for _, tc := range []struct {
		name      string
		operation error
		close     error
	}{
		{"success", nil, nil},
		{"early operation failure", operationErr, nil},
		{"close failure", nil, closeErr},
		{"operation and close failure", operationErr, closeErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			closer := &migrationMemoryCloser{err: tc.close}
			run := func() (status LegacyStatePairStatus, result error) {
				defer closeLegacyPair(&status, &result, closer)
				if tc.operation != nil {
					return LegacyStatePairStatus{}, tc.operation
				}
				return valid, nil
			}
			status, err := run()
			if closer.calls != 1 {
				t.Fatalf("source closed %d times, want once", closer.calls)
			}
			if tc.operation == nil && tc.close == nil {
				if err != nil || status != valid {
					t.Fatalf("success changed: status=%+v err=%v", status, err)
				}
			} else if status != (LegacyStatePairStatus{}) {
				t.Fatal("failed pair returned a nonzero status")
			}
			if tc.operation != nil && !errors.Is(err, tc.operation) || tc.close != nil && !errors.Is(err, tc.close) {
				t.Fatalf("operation or close error lost: %v", err)
			}
			if tc.close == nil && err != tc.operation || tc.operation == nil && err != tc.close {
				t.Fatal("sole error identity changed")
			}
			if tc.operation != nil {
				var got *migrationCloseOperationError
				if !errors.As(err, &got) || got != operationErr {
					t.Fatal("typed operation cause was lost")
				}
			}
			if tc.close != nil {
				var got *migrationCloseError
				if !errors.As(err, &got) || got != closeErr {
					t.Fatal("typed close cause was lost")
				}
			}
		})
	}
}

func TestMigrationCloseFailureDoesNotUndoCompletedStageMemory(t *testing.T) {
	closeErr := &migrationCloseError{}
	closer := &migrationMemoryCloser{err: closeErr}
	staged := false
	run := func() (result error) {
		defer closeLegacySource(&result, closer)
		staged = true // Represents a completed write, not a real store operation.
		return nil
	}
	if err := run(); err != closeErr || closer.calls != 1 || !staged {
		t.Fatalf("completed synthetic stage was lost or close error changed: %v", err)
	}
}
