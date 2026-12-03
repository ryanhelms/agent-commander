//go:build darwin || linux

package privatestore

import (
	"bytes"
	"errors"
	"testing"
)

func TestRecoveryKeyReadClearsBufferMemory(t *testing.T) {
	readFailure := errors.New("synthetic read failure")
	for _, tc := range []struct {
		name    string
		size    int
		exists  bool
		readErr error
		want    error
	}{
		{"valid", 32, true, nil, nil},
		{"malformed", 31, true, nil, ErrInstanceStoreRecoveryRequired},
		{"absent", 0, false, nil, nil},
		{"read failure with partial buffer", 12, false, readFailure, readFailure},
		{"read failure takes precedence", 12, true, readFailure, readFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := bytes.Repeat([]byte{0xa5}, tc.size)
			err := validateRecoveryKeyRead(key, tc.exists, tc.readErr)
			if tc.readErr != nil && err != tc.readErr {
				t.Fatalf("read error was changed: %v", err)
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if !bytes.Equal(key, make([]byte, len(key))) {
				t.Fatal("temporary key buffer was not cleared")
			}
		})
	}
}
