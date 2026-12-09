//go:build !darwin && !linux

package privatestore

import (
	"context"
	"errors"
	"testing"
)

func TestUnsupportedPlatformFailsClosed(t *testing.T) {
	if _, err := OpenDirectory("unused"); !errors.Is(err, ErrUnsupported) {
		t.Fatal("directory did not fail closed")
	}
	if _, err := OpenInstanceRegistry(nil); !errors.Is(err, ErrUnsupported) {
		t.Fatal("registry did not fail closed")
	}
	if _, err := OpenInstanceStore("unused", nil); !errors.Is(err, ErrUnsupported) {
		t.Fatal("instance did not fail closed")
	}
	var store *InstanceStore
	if err := store.View(context.Background(), "unused", 1, func([]byte, bool) error { return nil }); !errors.Is(err, ErrUnsupported) {
		t.Fatal("view did not fail closed")
	}
	if err := store.CheckLegacyDirectoryForRecovery(nil, PendingTransaction{}); !errors.Is(err, ErrUnsupported) {
		t.Fatal("recovery binding did not fail closed")
	}
}
