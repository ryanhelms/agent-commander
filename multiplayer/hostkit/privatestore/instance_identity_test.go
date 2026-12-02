//go:build darwin || linux

package privatestore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestInstanceIDStableAcrossReopenAndUnavailableAfterClose(t *testing.T) {
	home, state, store := transactionFixture(t)
	id, err := store.InstanceID()
	if err != nil || !validInstanceID(id) {
		t.Fatalf("instance ID %q: %v", id, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := store.InstanceID(); err == nil || got != "" {
		t.Fatalf("closed store returned %q: %v", got, err)
	}
	dir, err := openInstanceStore(home, state, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := newInstanceStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got, err := reopened.InstanceID(); err != nil || got != id {
		t.Fatalf("reopened ID %q, want %q: %v", got, id, err)
	}
	var nilStore *InstanceStore
	if got, err := nilStore.InstanceID(); err == nil || got != "" {
		t.Fatalf("nil store returned %q: %v", got, err)
	}
}

func TestInstanceIDUnavailableDuringRecovery(t *testing.T) {
	_, _, store := transactionFixture(t)
	id, err := store.InstanceID()
	if err != nil {
		t.Fatal(err)
	}
	if err := setRecord(store, "allow"); err != nil {
		t.Fatal(err)
	}
	store.checkpoint = func(stage string) error {
		if stage == "record" {
			return errors.New("simulated interruption")
		}
		return nil
	}
	if err := setRecord(store, "deny"); !errors.Is(err, ErrWriteUncertain) {
		t.Fatalf("write: %v", err)
	}
	if got, err := store.InstanceID(); !errors.Is(err, ErrTransactionRecoveryRequired) || got != "" {
		t.Fatalf("pending ID %q: %v", got, err)
	}
	pending, exists, err := store.Pending()
	if err != nil || !exists {
		t.Fatalf("pending: %t %v", exists, err)
	}
	if err := store.Recover(pending); err != nil {
		t.Fatal(err)
	}
	if got, err := store.InstanceID(); err != nil || got != id {
		t.Fatalf("recovered ID %q, want %q: %v", got, id, err)
	}
}

func TestInstanceIDUnavailableAfterStateOrMarkerReplacement(t *testing.T) {
	t.Run("state directory", func(t *testing.T) {
		_, state, store := transactionFixture(t)
		if err := os.Rename(state, state+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(state, 0700); err != nil {
			t.Fatal(err)
		}
		if got, err := store.InstanceID(); !errors.Is(err, ErrInstanceReplaced) || got != "" {
			t.Fatalf("replaced state ID %q: %v", got, err)
		}
	})
	t.Run("instance marker", func(t *testing.T) {
		home, _, store := transactionFixture(t)
		id, err := store.InstanceID()
		if err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(home, ".agent-commander", "security", "instances", id, instanceMarker)
		if err := os.WriteFile(marker, []byte("corrupt"), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := store.InstanceID(); !errors.Is(err, ErrInstanceStoreRecoveryRequired) || got != "" {
			t.Fatalf("replaced marker ID %q: %v", got, err)
		}
	})
	t.Run("instance key", func(t *testing.T) {
		home, _, store := transactionFixture(t)
		id, err := store.InstanceID()
		if err != nil {
			t.Fatal(err)
		}
		key := filepath.Join(home, ".agent-commander", "security", "instances", id, instanceKey)
		if err := os.WriteFile(key, make([]byte, 32), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := store.InstanceID(); !errors.Is(err, ErrInstanceStoreRecoveryRequired) || got != "" {
			t.Fatalf("replaced key ID %q: %v", got, err)
		}
	})
}
