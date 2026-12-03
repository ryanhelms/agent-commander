//go:build darwin || linux

package privatestore

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func transactionFixture(t *testing.T) (string, string, *InstanceStore) {
	t.Helper()
	home, state := instanceStoreFixture(t)
	dir, err := initializeInstanceStore(home, state, noCheckouts, nil)
	if err != nil {
		t.Fatal(err)
	}
	store, err := newInstanceStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if store.dir != nil {
			_ = store.Close()
		}
	})
	return home, state, store
}

func TestPendingRecoveryRequiresExactIdentity(t *testing.T) {
	_, _, s := transactionFixture(t)
	if err := setRecord(s, "allow"); err != nil {
		t.Fatal(err)
	}
	s.checkpoint = func(at string) error {
		if at == "record" {
			return errors.New("stop")
		}
		return nil
	}
	if err := setRecord(s, "deny"); !errors.Is(err, ErrWriteUncertain) {
		t.Fatal(err)
	}
	pending, exists, err := s.Pending()
	if err != nil || !exists {
		t.Fatalf("pending: %t %v", exists, err)
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "allow") || strings.Contains(string(raw), "deny") || strings.Contains(string(raw), "mac") {
		t.Fatalf("pending view exposes record contents: %s", raw)
	}
	for _, mismatch := range []PendingTransaction{
		{InstanceID: strings.Repeat("0", 32), Record: pending.Record, OperationID: pending.OperationID},
		{InstanceID: pending.InstanceID, Record: "credentials", OperationID: pending.OperationID},
		{InstanceID: pending.InstanceID, Record: pending.Record, OperationID: strings.Repeat("0", 32)},
	} {
		if err := s.Recover(mismatch); !errors.Is(err, ErrTransactionIdentityMismatch) {
			t.Fatalf("accepted mismatched recovery: %v", err)
		}
		if err := s.RecoverWithReplacement(mismatch, []byte("deny")); !errors.Is(err, ErrTransactionIdentityMismatch) {
			t.Fatalf("accepted mismatched replacement: %v", err)
		}
	}
	if _, _, err := s.ReadEntry("policy", 32); !errors.Is(err, ErrTransactionRecoveryRequired) {
		t.Fatalf("mismatched recovery cleared journal: %v", err)
	}
	if err := s.Recover(pending); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := s.Pending(); err != nil || exists {
		t.Fatalf("journal remains: %t %v", exists, err)
	}
}

func TestPendingIdentityCannotRecoverDifferentInstance(t *testing.T) {
	_, _, first := transactionFixture(t)
	_, _, second := transactionFixture(t)
	for _, s := range []*InstanceStore{first, second} {
		if err := setRecord(s, "allow"); err != nil {
			t.Fatal(err)
		}
		s.checkpoint = func(at string) error {
			if at == "record" {
				return errors.New("stop")
			}
			return nil
		}
		if err := setRecord(s, "deny"); !errors.Is(err, ErrWriteUncertain) {
			t.Fatal(err)
		}
	}
	firstPending, exists, err := first.Pending()
	if err != nil || !exists {
		t.Fatal(err)
	}
	secondPending, exists, err := second.Pending()
	if err != nil || !exists {
		t.Fatal(err)
	}
	if firstPending.InstanceID == secondPending.InstanceID {
		t.Fatal("distinct instances have same ID")
	}
	if err := second.Recover(firstPending); !errors.Is(err, ErrTransactionIdentityMismatch) {
		t.Fatalf("cross-instance recovery: %v", err)
	}
	if err := second.Recover(secondPending); err != nil {
		t.Fatal(err)
	}
	if err := first.Recover(firstPending); err != nil {
		t.Fatal(err)
	}
}

func TestPendingRejectsAuthenticallyStructuredTampering(t *testing.T) {
	_, _, s := transactionFixture(t)
	if err := setRecord(s, "allow"); err != nil {
		t.Fatal(err)
	}
	s.checkpoint = func(at string) error {
		if at == "record" {
			return errors.New("stop")
		}
		return nil
	}
	if err := setRecord(s, "deny"); !errors.Is(err, ErrWriteUncertain) {
		t.Fatal(err)
	}
	pending, exists, err := s.Pending()
	if err != nil || !exists {
		t.Fatal(err)
	}
	raw, exists, err := s.dir.ReadEntry(transactionFile, transactionLimit)
	if err != nil || !exists {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(raw), `"record":"policy"`, `"record":"credentials"`, 1)
	if tampered == string(raw) {
		t.Fatal("intent fixture did not match")
	}
	if err := s.dir.WriteAtomic(transactionFile, []byte(tampered)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Pending(); !errors.Is(err, ErrTransactionRecoveryRequired) {
		t.Fatalf("accepted unauthenticated identity: %v", err)
	}
	if err := s.Recover(pending); !errors.Is(err, ErrTransactionRecoveryRequired) {
		t.Fatalf("recovered tampered intent: %v", err)
	}
}

func TestPendingInProcessUncertaintyRequiresIdentity(t *testing.T) {
	_, _, s := transactionFixture(t)
	if err := setRecord(s, "allow"); err != nil {
		t.Fatal(err)
	}
	s.checkpoint = func(at string) error {
		if at == "clear" {
			return errors.New("stop")
		}
		return nil
	}
	if err := setRecord(s, "deny"); !errors.Is(err, ErrWriteUncertain) {
		t.Fatal(err)
	}
	pending, exists, err := s.Pending()
	if err != nil || !exists {
		t.Fatalf("in-process pending: %t %v", exists, err)
	}
	wrong := pending
	wrong.Record = "credentials"
	if err := s.Recover(wrong); !errors.Is(err, ErrTransactionIdentityMismatch) {
		t.Fatalf("accepted wrong identity: %v", err)
	}
	if _, _, err := s.ReadEntry("policy", 32); !errors.Is(err, ErrTransactionRecoveryRequired) {
		t.Fatalf("uncertainty cleared: %v", err)
	}
	if err := s.Recover(pending); err != nil {
		t.Fatal(err)
	}
	if data, exists, err := s.ReadEntry("policy", 32); err != nil || !exists || string(data) != "deny" {
		t.Fatalf("confirmed record %q %t %v", data, exists, err)
	}
}

func setRecord(s *InstanceStore, value string) error {
	return s.UpdateAtomic("policy", 32, func([]byte, bool) ([]byte, error) { return []byte(value), nil })
}

func TestInstanceStoreJournalNormalAndReservedNames(t *testing.T) {
	_, _, s := transactionFixture(t)
	if err := setRecord(s, "allow"); err != nil {
		t.Fatal(err)
	}
	if data, exists, err := s.ReadEntry("policy", 32); err != nil || !exists || string(data) != "allow" {
		t.Fatalf("record %q %t %v", data, exists, err)
	}
	for _, name := range []string{".transaction", ".TRANSACTION", ".instance-key", ".INSTANCE-KEY", "INSTANCE.MARKER", "Policy", "PÓLICY", "poli\u0301cy", strings.Repeat("a", 129)} {
		if err := s.UpdateAtomic(name, 32, func([]byte, bool) ([]byte, error) { return []byte("bad"), nil }); err == nil {
			t.Fatalf("accepted reserved name %q", name)
		}
		if _, _, err := s.ReadEntry(name, 32); err == nil {
			t.Fatalf("read reserved name %q", name)
		}
	}
}

func TestInstanceStoreJournalRecoveryAcrossReopen(t *testing.T) {
	for _, stage := range []string{"intent", "record", "clear"} {
		t.Run(stage, func(t *testing.T) {
			home, state, s := transactionFixture(t)
			if err := setRecord(s, "allow"); err != nil {
				t.Fatal(err)
			}
			s.checkpoint = func(at string) error {
				if at == stage {
					return errors.New("simulated crash")
				}
				return nil
			}
			if err := setRecord(s, "deny"); !errors.Is(err, ErrWriteUncertain) {
				t.Fatalf("revocation interruption: %v", err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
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
			_, _, err = reopened.ReadEntry("policy", 32)
			if stage == "clear" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, ErrTransactionRecoveryRequired) {
				t.Fatalf("pending read admitted: %v", err)
			}
			pending, exists, err := reopened.Pending()
			if err != nil || !exists || pending.Record != "policy" {
				t.Fatalf("pending identity: %+v %t %v", pending, exists, err)
			}
			err = reopened.Recover(pending)
			if stage == "intent" {
				if !errors.Is(err, ErrTransactionConflict) {
					t.Fatalf("expected conflict: %v", err)
				}
				if _, _, err := reopened.ReadEntry("policy", 32); !errors.Is(err, ErrTransactionRecoveryRequired) {
					t.Fatalf("conflict cleared: %v", err)
				}
				if err := reopened.RecoverWithReplacement(pending, []byte("wrong")); !errors.Is(err, ErrTransactionConflict) {
					t.Fatalf("accepted different recovery: %v", err)
				}
				if err := reopened.RecoverWithReplacement(pending, []byte("deny")); err != nil {
					t.Fatal(err)
				}
				if data, _, err := reopened.ReadEntry("policy", 32); err != nil || string(data) != "deny" {
					t.Fatalf("resumed revocation %q: %v", data, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if data, _, err := reopened.ReadEntry("policy", 32); err != nil || string(data) != "deny" {
				t.Fatalf("recovered %q: %v", data, err)
			}
		})
	}
}

func TestInstanceStoreJournalRejectsCorruptionAndMissingKey(t *testing.T) {
	home, state, s := transactionFixture(t)
	if err := setRecord(s, "allow"); err != nil {
		t.Fatal(err)
	}
	s.checkpoint = func(at string) error {
		if at == "record" {
			return errors.New("stop")
		}
		return nil
	}
	if err := setRecord(s, "deny"); !errors.Is(err, ErrWriteUncertain) {
		t.Fatal(err)
	}
	pending, exists, err := s.Pending()
	if err != nil || !exists {
		t.Fatalf("pending: %t %v", exists, err)
	}
	if err := s.dir.WriteAtomic(transactionFile, []byte(`{"bad":true}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Pending(); !errors.Is(err, ErrTransactionRecoveryRequired) {
		t.Fatalf("tampered intent exposed: %v", err)
	}
	if err := s.Recover(pending); !errors.Is(err, ErrTransactionRecoveryRequired) {
		t.Fatalf("corrupt intent: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	_, record, err := getInstanceStoreRecord(home, state, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(home, ".agent-commander", "security", "instances", record.ID, instanceKey)
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if dir, err := openInstanceStore(home, state, noCheckouts); !errors.Is(err, ErrInstanceStoreRecoveryRequired) {
		if dir != nil {
			dir.Close()
		}
		t.Fatalf("missing key accepted: %v", err)
	}
}

func TestInstanceStoreRejectsLengthValidCorruptKey(t *testing.T) {
	home, state, s := transactionFixture(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	_, record, err := getInstanceStoreRecord(home, state, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(home, ".agent-commander", "security", "instances", record.ID, instanceKey)
	if err := os.WriteFile(key, make([]byte, 32), 0600); err != nil {
		t.Fatal(err)
	}
	if dir, err := openInstanceStore(home, state, noCheckouts); !errors.Is(err, ErrInstanceStoreRecoveryRequired) {
		if dir != nil {
			dir.Close()
		}
		t.Fatalf("corrupt key accepted: %v", err)
	}
}

func TestInstanceStoreRealProcessInterruption(t *testing.T) {
	if stage := os.Getenv("COMMANDER_TXN_CRASH_STAGE"); stage != "" {
		home, state := os.Getenv("COMMANDER_TXN_HOME"), os.Getenv("COMMANDER_TXN_STATE")
		dir, err := openInstanceStore(home, state, noCheckouts)
		if err != nil {
			t.Fatal(err)
		}
		s, err := newInstanceStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		s.checkpoint = func(at string) error {
			if at == stage {
				os.Exit(0)
			}
			return nil
		}
		if err := setRecord(s, "deny"); err != nil {
			t.Fatal(err)
		}
		t.Fatal("crash checkpoint was not reached")
	}
	for _, stage := range []string{"intent", "record"} {
		t.Run(stage, func(t *testing.T) {
			home, state, s := transactionFixture(t)
			if err := setRecord(s, "allow"); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestInstanceStoreRealProcessInterruption$")
			cmd.Env = append(os.Environ(), "COMMANDER_TXN_CRASH_STAGE="+stage, "COMMANDER_TXN_HOME="+home, "COMMANDER_TXN_STATE="+state)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("child: %v: %s", err, strings.TrimSpace(string(output)))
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
			if _, _, err := reopened.ReadEntry("policy", 32); !errors.Is(err, ErrTransactionRecoveryRequired) {
				t.Fatalf("crash admitted read: %v", err)
			}
			pending, exists, err := reopened.Pending()
			if err != nil || !exists {
				t.Fatalf("pending: %t %v", exists, err)
			}
			err = reopened.Recover(pending)
			if stage == "intent" && !errors.Is(err, ErrTransactionConflict) || stage == "record" && err != nil {
				t.Fatalf("recovery: %v", err)
			}
		})
	}
}

func TestRecoverWithReplacementChecksExactPendingBytesBeforeAndAfterWrite(t *testing.T) {
	for _, point := range []string{"intent", "record"} {
		t.Run(point, func(t *testing.T) {
			_, _, s := transactionFixture(t)
			if err := setRecord(s, "before"); err != nil {
				t.Fatal(err)
			}
			s.checkpoint = func(at string) error {
				if at == point {
					return errors.New("stop")
				}
				return nil
			}
			if err := setRecord(s, "after"); !errors.Is(err, ErrWriteUncertain) {
				t.Fatal(err)
			}
			pending, exists, err := s.Pending()
			if err != nil || !exists {
				t.Fatalf("pending: %v", err)
			}
			wrong := pending
			wrong.OperationID = strings.Repeat("0", 32)
			if err := s.RecoverWithReplacement(wrong, []byte("after")); !errors.Is(err, ErrTransactionIdentityMismatch) {
				t.Fatalf("wrong operation: %v", err)
			}
			if err := s.RecoverWithReplacement(pending, []byte("different")); !errors.Is(err, ErrTransactionConflict) {
				t.Fatalf("wrong replacement: %v", err)
			}
			if _, _, err := s.ReadEntry("policy", 32); !errors.Is(err, ErrTransactionRecoveryRequired) {
				t.Fatalf("conflict cleared pending state: %v", err)
			}
			s.checkpoint = nil
			if err := s.RecoverWithReplacement(pending, []byte("after")); err != nil {
				t.Fatal(err)
			}
			data, exists, err := s.ReadEntry("policy", 32)
			if err != nil || !exists || string(data) != "after" {
				t.Fatalf("recovered: %t %v", exists, err)
			}
			if err := s.RecoverWithReplacement(pending, []byte("after")); !errors.Is(err, ErrTransactionRecoveryRequired) {
				t.Fatalf("missing intent: %v", err)
			}
		})
	}
}

func TestRecoverWithReplacementDoesNotClearUncertainMissingIntent(t *testing.T) {
	_, _, s := transactionFixture(t)
	s.uncertain = true
	s.uncertainIdentity = PendingTransaction{InstanceID: s.id, Record: "policy", OperationID: strings.Repeat("1", 32)}
	if err := s.RecoverWithReplacement(s.uncertainIdentity, []byte("after")); !errors.Is(err, ErrTransactionRecoveryRequired) {
		t.Fatalf("missing intent: %v", err)
	}
	if !s.uncertain {
		t.Fatal("missing intent cleared uncertainty")
	}
}
