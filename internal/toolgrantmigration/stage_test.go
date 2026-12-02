package toolgrantmigration

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"agentcommander.network/hostkit/privatestore"
)

type memoryStore struct {
	data     []byte
	pending  bool
	writeErr error
}

func (s *memoryStore) ReadEntry(_ string, _ int64) ([]byte, bool, error) {
	if s.pending {
		return nil, false, privatestore.ErrTransactionRecoveryRequired
	}
	return bytes.Clone(s.data), s.data != nil, nil
}
func (s *memoryStore) UpdateAtomic(_ string, _ int64, fn func([]byte, bool) ([]byte, error)) error {
	if s.pending {
		return privatestore.ErrTransactionRecoveryRequired
	}
	data, err := fn(bytes.Clone(s.data), s.data != nil)
	if err != nil {
		return err
	}
	if s.writeErr != nil {
		return s.writeErr
	}
	s.data = bytes.Clone(data)
	return nil
}

func TestStagePreservesExactLegacyBytesAndRefusesOverwrite(t *testing.T) {
	project := t.TempDir()
	legacyPath := filepath.Join(t.TempDir(), "tool-grants.json")
	legacy := []byte(fmt.Sprintf("{\n  \"projects\": [{\"path\":%q,\"tools\":{\"missing.tool\":{\"version\":2,\"settings\":{\"choice\":\"yes\"}}}}]\n}\n", project))
	if err := os.WriteFile(legacyPath, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	store := &memoryStore{}
	if err := inspect(store, legacy); !errors.Is(err, ErrStagedMissing) {
		t.Fatalf("missing: %v", err)
	}
	if err := stage(store, legacy); err != nil {
		t.Fatal(err)
	}
	if err := inspect(store, legacy); err != nil {
		t.Fatal(err)
	}
	if err := stage(store, legacy); !errors.Is(err, ErrAlreadyStaged) {
		t.Fatalf("repeated stage: %v", err)
	}
	if err := stage(store, []byte(`{"projects":[]}`)); !errors.Is(err, ErrAlreadyStaged) {
		t.Fatalf("overwrite: %v", err)
	}
	if err := inspect(store, []byte(`{"projects":[]}`)); !errors.Is(err, ErrStagedMismatch) {
		t.Fatalf("mismatch: %v", err)
	}
	if got, err := os.ReadFile(legacyPath); err != nil || !bytes.Equal(got, legacy) {
		t.Fatalf("legacy source changed: %v", err)
	}
}

func TestStageRejectsInvalidLegacyDataWithoutWriting(t *testing.T) {
	project := t.TempDir()
	for _, raw := range [][]byte{nil, []byte(`{}`), []byte(`{"projects":[]} {}`), []byte(fmt.Sprintf(`{"projects":[{"path":%q,"tools":{"missing.tool":0}}]}`, project)), bytes.Repeat([]byte("x"), maxBytes+1)} {
		store := &memoryStore{}
		if err := stage(store, raw); err == nil || store.data != nil {
			t.Fatalf("invalid snapshot was staged: %v", err)
		}
	}
}

func TestStageAndInspectFailClosedWhileRecoveryPending(t *testing.T) {
	legacy := []byte(`{"projects":[]}`)
	store := &memoryStore{pending: true}
	if err := stage(store, legacy); !errors.Is(err, privatestore.ErrTransactionRecoveryRequired) {
		t.Fatalf("pending stage: %v", err)
	}
	if err := inspect(store, legacy); !errors.Is(err, privatestore.ErrTransactionRecoveryRequired) {
		t.Fatalf("pending inspect: %v", err)
	}
	store.pending = false
	store.writeErr = errors.Join(privatestore.ErrTransactionRecoveryRequired, privatestore.ErrWriteUncertain)
	if err := stage(store, legacy); !errors.Is(err, privatestore.ErrWriteUncertain) || !errors.Is(err, privatestore.ErrTransactionRecoveryRequired) {
		t.Fatalf("uncertain write: %v", err)
	}
	if store.data != nil {
		t.Fatal("failed write changed simulated record")
	}
}
