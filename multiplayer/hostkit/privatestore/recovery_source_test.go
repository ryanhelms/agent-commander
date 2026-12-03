//go:build darwin || linux

package privatestore

import (
	"errors"
	"os"
	"testing"
)

func TestCheckStateDirectoryForRecovery(t *testing.T) {
	_, state, store := transactionFixture(t)
	store.checkpoint = func(stage string) error {
		if stage == "intent" {
			return errors.New("interrupt")
		}
		return nil
	}
	if err := setRecord(store, "new"); !errors.Is(err, ErrWriteUncertain) {
		t.Fatalf("interrupt: %v", err)
	}
	pending, exists, err := store.Pending()
	if err != nil || !exists {
		t.Fatalf("pending: %t %v", exists, err)
	}
	if err := store.CheckStateDirectoryForRecovery(state, pending); err != nil {
		t.Fatal(err)
	}
	other := pending
	other.Record = "different-feature"
	if err := store.CheckStateDirectoryForRecovery(state, other); !errors.Is(err, ErrTransactionIdentityMismatch) {
		t.Fatalf("cross-feature: %v", err)
	}
	other = pending
	other.OperationID = "different-operation"
	if err := store.CheckStateDirectoryForRecovery(state, other); !errors.Is(err, ErrTransactionIdentityMismatch) {
		t.Fatalf("operation: %v", err)
	}
	if _, exists, err := store.Pending(); err != nil || !exists {
		t.Fatalf("identity check cleared intent: %t %v", exists, err)
	}
	if err := store.RecoverWithReplacement(pending, []byte("other")); !errors.Is(err, ErrTransactionConflict) {
		t.Fatalf("incorrect replacement accepted: %v", err)
	}
	if err := os.Rename(state, state+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckStateDirectoryForRecovery(state, pending); err == nil {
		t.Fatal("replaced state directory accepted")
	}
}

func TestCheckStateDirectoryForRecoveryThenResume(t *testing.T) {
	_, state, store := transactionFixture(t)
	store.checkpoint = func(stage string) error {
		if stage == "intent" {
			return errors.New("interrupt")
		}
		return nil
	}
	if err := setRecord(store, "new"); !errors.Is(err, ErrWriteUncertain) {
		t.Fatalf("interrupt: %v", err)
	}
	pending, exists, err := store.Pending()
	if err != nil || !exists {
		t.Fatalf("pending: %t %v", exists, err)
	}
	if err := store.CheckStateDirectoryForRecovery(state, pending); err != nil {
		t.Fatal(err)
	}
	store.checkpoint = nil
	if err := store.RecoverWithReplacement(pending, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckStateDirectory(state); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := store.Pending(); err != nil || exists {
		t.Fatalf("pending after recovery: %t %v", exists, err)
	}
}
