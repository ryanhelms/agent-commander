//go:build darwin || linux

package privatestore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyDirectoryBindingRejectsSubstitution(t *testing.T) {
	for _, recovery := range []bool{false, true} {
		name := "normal"
		if recovery {
			name = "recovery"
		}
		t.Run(name, func(t *testing.T) {
			_, state, store := transactionFixture(t)
			var pending PendingTransaction
			if recovery {
				store.checkpoint = func(stage string) error {
					if stage == "intent" {
						return errors.New("interrupt")
					}
					return nil
				}
				if err := setRecord(store, "replacement"); !errors.Is(err, ErrWriteUncertain) {
					t.Fatalf("interrupt: %v", err)
				}
				var exists bool
				var err error
				pending, exists, err = store.Pending()
				if err != nil || !exists {
					t.Fatalf("pending: %t %v", exists, err)
				}
				if err := store.CheckStateDirectoryForRecovery(state, pending); err != nil {
					t.Fatal(err)
				}
			} else if err := store.CheckStateDirectory(state); err != nil {
				t.Fatal(err)
			}
			parent := filepath.Dir(state)
			spare, saved := filepath.Join(parent, "substitute"), filepath.Join(parent, "saved")
			if err := os.Mkdir(spare, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(state, saved); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(spare, state); err != nil {
				t.Fatal(err)
			}
			source, err := OpenLegacyDirectory(state)
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			if err := os.Rename(state, spare); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(saved, state); err != nil {
				t.Fatal(err)
			}
			if recovery {
				err = store.CheckLegacyDirectoryForRecovery(source, pending)
			} else {
				err = store.CheckLegacyDirectory(source)
			}
			if err == nil {
				t.Fatal("accepted substituted held directory after original path was restored")
			}
			legitimate, err := OpenLegacyDirectory(state)
			if err != nil {
				t.Fatal(err)
			}
			defer legitimate.Close()
			if recovery {
				wrong := pending
				wrong.Record = "other-feature"
				if err := store.CheckLegacyDirectoryForRecovery(legitimate, wrong); !errors.Is(err, ErrTransactionIdentityMismatch) {
					t.Fatalf("other feature: %v", err)
				}
				err = store.CheckLegacyDirectoryForRecovery(legitimate, pending)
			} else {
				err = store.CheckLegacyDirectory(legitimate)
			}
			if err != nil {
				t.Fatalf("enrolled source rejected: %v", err)
			}
		})
	}
}
