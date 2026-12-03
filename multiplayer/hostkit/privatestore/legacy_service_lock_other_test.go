//go:build !darwin && !linux

package privatestore

import (
	"errors"
	"testing"
)

func TestLegacyServiceLockUnsupported(t *testing.T) {
	if lease, err := OpenLegacyServiceLock("/state"); lease != nil || !errors.Is(err, ErrUnsupported) {
		t.Fatalf("open: %v %v", lease, err)
	}
	var lease LegacyServiceLock
	if !errors.Is(lease.Validate(), ErrUnsupported) || !errors.Is(lease.Close(), ErrUnsupported) {
		t.Fatal("unsupported methods did not fail closed")
	}
}
