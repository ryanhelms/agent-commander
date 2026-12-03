package toolgrantmigration

import (
	"bytes"
	"errors"
	"testing"
)

type legacyCloseMemorySource struct {
	closeErr      error
	closes, reads int
	secondReadErr error
}

func (s *legacyCloseMemorySource) Close() error { s.closes++; return s.closeErr }
func (s *legacyCloseMemorySource) ReadEntry(name string, limit int64) ([]byte, bool, error) {
	if name != legacyGrantFile || limit != maxBytes {
		panic("unexpected legacy read")
	}
	s.reads++
	if s.reads == 2 && s.secondReadErr != nil {
		return nil, false, s.secondReadErr
	}
	return []byte(`{"projects":[]}`), true, nil
}

func TestLegacyCloseResultMemory(t *testing.T) {
	operationErr := errors.New("synthetic operation failure")
	closeErr := errors.New("synthetic close failure")
	for _, tc := range []struct {
		name             string
		operation, close error
	}{
		{"success", nil, nil},
		{"operation only", operationErr, nil},
		{"close only", nil, closeErr},
		{"both errors", operationErr, closeErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &legacyCloseMemorySource{closeErr: tc.close}
			run := func() (result error) { defer closeLegacySource(&result, source); return tc.operation }
			got := run()
			if tc.operation == nil && tc.close == nil && got != nil {
				t.Fatalf("success returned %v", got)
			}
			if tc.operation != nil && !errors.Is(got, tc.operation) {
				t.Fatalf("operation cause lost: %v", got)
			}
			if tc.close != nil && !errors.Is(got, tc.close) {
				t.Fatalf("close cause lost: %v", got)
			}
			if tc.close == nil && got != tc.operation {
				t.Fatalf("sole operation identity changed: %v", got)
			}
			if tc.operation == nil && got != tc.close {
				t.Fatalf("sole close identity changed: %v", got)
			}
			if source.closes != 1 {
				t.Fatalf("closed %d times", source.closes)
			}
		})
	}
}

func TestLegacyCloseRetainsSimulatedStageMemory(t *testing.T) {
	closeErr := errors.New("synthetic close failure")
	recheckErr := errors.New("synthetic second read failure")
	for _, tc := range []struct {
		name    string
		recheck error
	}{
		{"close after successful stage", nil},
		{"close and failed recheck after stage", recheckErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &legacyCloseMemorySource{closeErr: closeErr, secondReadErr: tc.recheck}
			target := &memoryStore{}
			run := func() (result error) {
				defer closeLegacySource(&result, source)
				return stageLegacyFile(target, source)
			}
			got := run()
			if !errors.Is(got, closeErr) || tc.recheck != nil && !errors.Is(got, tc.recheck) {
				t.Fatalf("missing independent cause: %v", got)
			}
			if source.closes != 1 || source.reads != 2 {
				t.Fatalf("closes=%d reads=%d", source.closes, source.reads)
			}
			if !bytes.Equal(target.data, []byte(`{"projects":[]}`)) {
				t.Fatalf("simulated staged bytes changed: %q", target.data)
			}
		})
	}
}
