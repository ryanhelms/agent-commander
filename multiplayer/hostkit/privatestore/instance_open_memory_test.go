//go:build darwin || linux

package privatestore

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

type syntheticOpenError struct{}

func (*syntheticOpenError) Error() string { return "synthetic read failure" }

func TestLoadInstanceStoreIdentityMemory(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	validMarker, err := json.Marshal(storeMarker{Version: 1, InstanceID: id})
	if err != nil {
		t.Fatal(err)
	}
	invalidID, err := json.Marshal(storeMarker{Version: 1, InstanceID: "bad"})
	if err != nil {
		t.Fatal(err)
	}
	readFailure := &syntheticOpenError{}
	closeFailure := errors.New("synthetic close failure")
	for _, tc := range []struct {
		name         string
		marker       []byte
		markerExists bool
		markerErr    error
		keySize      int
		keyExists    bool
		keyErr       error
		closeErr     error
		wantErr      error
		wantReadKey  bool
	}{
		{"success", validMarker, true, nil, 32, true, nil, closeFailure, nil, true},
		{"marker missing", nil, false, nil, 32, true, nil, nil, ErrInstanceStoreRecoveryRequired, false},
		{"marker read failure", validMarker, true, readFailure, 32, true, nil, closeFailure, readFailure, false},
		{"noncanonical marker", append(append([]byte(nil), validMarker...), ' '), true, nil, 32, true, nil, nil, ErrInstanceStoreRecoveryRequired, false},
		{"invalid instance id", invalidID, true, nil, 32, true, nil, nil, ErrInstanceStoreRecoveryRequired, false},
		{"key missing with bytes", validMarker, true, nil, 32, false, nil, nil, ErrInstanceStoreRecoveryRequired, true},
		{"key short", validMarker, true, nil, 31, true, nil, nil, ErrInstanceStoreRecoveryRequired, true},
		{"key read failure with bytes", validMarker, true, nil, 32, true, readFailure, closeFailure, readFailure, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := bytes.Repeat([]byte{0xa5}, tc.keySize)
			reads, closes := 0, 0
			gotID, gotKey, err := loadInstanceStoreIdentity(func(name string, limit int64) ([]byte, bool, error) {
				reads++
				switch reads {
				case 1:
					if name != instanceMarker || limit != 1024 {
						t.Fatalf("unexpected marker read: %q %d", name, limit)
					}
					return tc.marker, tc.markerExists, tc.markerErr
				case 2:
					if name != instanceKey || limit != 32 {
						t.Fatalf("unexpected key read: %q %d", name, limit)
					}
					return key, tc.keyExists, tc.keyErr
				default:
					t.Fatal("unexpected extra read")
					return nil, false, nil
				}
			}, func() error {
				closes++
				return tc.closeErr
			})
			wantReads := 1
			if tc.wantReadKey {
				wantReads = 2
			}
			if reads != wantReads {
				t.Fatalf("got %d reads, want %d", reads, wantReads)
			}
			if tc.wantErr == nil {
				if err != nil || closes != 0 || gotID != id || !bytes.Equal(gotKey, bytes.Repeat([]byte{0xa5}, 32)) {
					t.Fatalf("successful ownership transfer failed: id=%q closes=%d err=%v", gotID, closes, err)
				}
				clear(gotKey)
				return
			}
			if gotID != "" || gotKey != nil || closes != 1 || !errors.Is(err, tc.wantErr) {
				t.Fatalf("unexpected failure: id=%q closes=%d err=%v", gotID, closes, err)
			}
			if tc.closeErr == nil && err != tc.wantErr {
				t.Fatal("sole error identity changed")
			}
			if tc.closeErr != nil && !errors.Is(err, tc.closeErr) {
				t.Fatal("independent close error was lost")
			}
			if errors.Is(tc.wantErr, readFailure) {
				var got *syntheticOpenError
				if !errors.As(err, &got) || got != readFailure {
					t.Fatal("typed read error was lost")
				}
			}
			if tc.wantReadKey && !bytes.Equal(key, make([]byte, len(key))) {
				t.Fatal("returned failed key buffer was not cleared")
			}
		})
	}
}

func TestCloseWithCauseMemory(t *testing.T) {
	operationErr := errors.New("synthetic operation failure")
	closeErr := errors.New("synthetic close failure")
	for _, tc := range []struct {
		name      string
		operation error
		close     error
	}{
		{"neither", nil, nil},
		{"operation only", operationErr, nil},
		{"close only", nil, closeErr},
		{"both", operationErr, closeErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			err := closeWithCause(tc.operation, func() error { calls++; return tc.close })
			if calls != 1 || (tc.operation == nil && tc.close == nil && err != nil) ||
				(tc.operation != nil && !errors.Is(err, tc.operation)) || (tc.close != nil && !errors.Is(err, tc.close)) {
				t.Fatalf("lost cause or incorrect close count: calls=%d err=%v", calls, err)
			}
			if tc.operation == nil && err != tc.close || tc.close == nil && err != tc.operation {
				t.Fatal("sole error identity changed")
			}
		})
	}
}
