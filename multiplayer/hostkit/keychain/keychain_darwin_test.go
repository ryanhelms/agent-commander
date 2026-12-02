//go:build darwin && cgo

package keychain

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"slices"
	"testing"
)

// This uses only unique disposable items and does not change Keychain settings.
func TestNativeGenericPassword(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_KEYCHAIN_PRIMITIVE") != "1" {
		t.Skip("set COMMANDER_TEST_KEYCHAIN_PRIMITIVE=1 for disposable noninteractive items")
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	suffix := hex.EncodeToString(random[:])
	if _, err := New("Agent Commander Primitive Test "+suffix, Options{NonInteractive: true}); !errors.Is(err, ErrNonInteractiveUnavailable) {
		t.Fatalf("unverified noninteractive access was not refused: %v", err)
	}
	cases := []struct {
		name, service string
		options       Options
	}{
		{"default-search", "Agent Commander Primitive Test " + suffix, Options{}},
		{"default-only", "Agent Commander Primitive Test " + suffix, Options{DefaultOnly: true}},
		{"legacy-service", "Agent Commander Multiplayer", Options{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, err := New(tc.service, tc.options)
			if err != nil {
				t.Fatal(err)
			}
			account := "temporary-test-" + suffix
			if err := store.Create(account, []byte("disposable fixture")); err != nil {
				t.Fatalf("create noninteractive item: %v", err)
			}
			t.Cleanup(func() {
				if err := store.Delete(account); err != nil {
					t.Errorf("delete disposable item: %v", err)
					return
				}
				if _, err := store.Load(account); err == nil {
					t.Error("disposable item remains after deletion")
				} else {
					var status StatusError
					if !errors.As(err, &status) || status.Status != -25300 {
						t.Errorf("could not verify cleanup: %v", err)
					}
				}
			})
			if err := store.Create(account, []byte("duplicate")); err == nil {
				t.Fatal("duplicate create succeeded")
			} else {
				var status StatusError
				if !errors.As(err, &status) || status.Status != -25299 {
					t.Fatalf("duplicate: %v", err)
				}
			}
			value, err := store.Load(account)
			if err != nil || string(value) != "disposable fixture" {
				t.Fatalf("load failed: %v", err)
			}
			if err := store.Save(account, []byte("updated fixture")); err != nil {
				t.Fatalf("update failed: %v", err)
			}
			value, err = store.Load(account)
			if err != nil || string(value) != "updated fixture" {
				t.Fatalf("updated item could not be read: %v", err)
			}
			accounts, err := store.Accounts(8192)
			if err != nil || !slices.Contains(accounts, account) {
				t.Fatalf("list failed: %v", err)
			}
		})
	}
}
