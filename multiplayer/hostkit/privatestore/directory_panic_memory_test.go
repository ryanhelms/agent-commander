//go:build darwin || linux

package privatestore

import (
	"errors"
	"testing"
)

func TestCloseDirectoryOnPanicPreservesOriginalInMemory(t *testing.T) {
	for _, tc := range []struct {
		name       string
		closeError bool
		closePanic bool
	}{
		{"close succeeds", false, false},
		{"close error", true, false},
		{"close panics", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sentinel := errors.New("original synthetic panic")
			calls := 0
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				func() {
					defer closeDirectoryOnPanic(func() error {
						calls++
						if tc.closePanic {
							panic("synthetic close panic")
						}
						if tc.closeError {
							return errors.New("synthetic close error")
						}
						return nil
					})
					panic(sentinel)
				}()
			}()
			if recovered != sentinel || calls != 1 {
				t.Fatalf("panic=%v closes=%d", recovered, calls)
			}
		})
	}
}

func TestCloseDirectoryOnPanicIgnoresNormalReturnInMemory(t *testing.T) {
	calls := 0
	func() {
		defer closeDirectoryOnPanic(func() error { calls++; return nil })
	}()
	if calls != 0 {
		t.Fatal("normal return closed the directory")
	}
}
