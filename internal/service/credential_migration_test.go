package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"agentcommander.network/hostkit/privatestore"
)

type credentialTestStore struct {
	value        []byte
	exists       bool
	err          error
	beforeCommit func()
}

func TestCredentialStageFromCheckout(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, checkout := filepath.Join(base, "home"), filepath.Join(base, "checkout")
	for _, dir := range []string{home, checkout, filepath.Join(checkout, ".git")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	legacy := []byte(`{"tokens":{"synthetic-digest":"worker-1"},"receipts":{"synthetic-receipt":{"intent":"sample","target":"run-1"}}}`)
	if err := os.WriteFile(filepath.Join(checkout, "state.json"), legacy, 0600); err != nil {
		t.Fatal(err)
	}
	roots := func() ([]string, error) { return []string{checkout}, nil }
	registry, err := privatestore.OpenInstanceRegistry(roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := privatestore.InitializeInstanceStore(checkout, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := StageLegacyWorkerCredentials(store, checkout); err != nil {
		t.Fatal(err)
	}
	if err := InspectLegacyWorkerCredentials(store, checkout); err != nil {
		t.Fatal(err)
	}
	if err := StageLegacyWorkerCredentials(store, checkout); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(checkout, "state.json"))
	if err != nil || !bytes.Equal(got, legacy) {
		t.Fatal("legacy state changed")
	}
	entries, err := os.ReadDir(checkout)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !reflect.DeepEqual(names, []string{".git", "state.json"}) {
		t.Fatal("unexpected checkout-side staging file")
	}
	other := filepath.Join(base, "other")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	if err := StageLegacyWorkerCredentials(store, other); !errors.Is(err, privatestore.ErrInstanceReplaced) {
		t.Fatalf("other service source: %v", err)
	}
}

func (s *credentialTestStore) ReadEntry(string, int64) ([]byte, bool, error) {
	if s.err != nil {
		return nil, false, s.err
	}
	return bytes.Clone(s.value), s.exists, nil
}

func (s *credentialTestStore) UpdateAtomic(_ string, _ int64, update func([]byte, bool) ([]byte, error)) error {
	if s.err != nil {
		return s.err
	}
	value, err := update(s.value, s.exists)
	if err != nil {
		return err
	}
	if s.beforeCommit != nil {
		s.beforeCommit()
	}
	s.value, s.exists = bytes.Clone(value), true
	return nil
}

type credentialTestSource struct {
	value  []byte
	exists bool
	reads  int
	onRead func(int)
}

func (s *credentialTestSource) ReadEntry(string, int64) ([]byte, bool, error) {
	s.reads++
	if s.onRead != nil {
		s.onRead(s.reads)
	}
	return bytes.Clone(s.value), s.exists, nil
}

func TestCredentialStageUsesExistingStateDecoder(t *testing.T) {
	source := &credentialTestSource{exists: true, value: []byte(`{"Tokens":{"synthetic-digest":"worker-1"},"Receipts":{"synthetic-receipt":{"intent":"sample","target":"run-1"}},"runs":[]}`)}
	store := &credentialTestStore{}
	if err := stageLegacyCredentials(store, source); err != nil {
		t.Fatal(err)
	}
	if err := inspectLegacyCredentials(store, source); err != nil {
		t.Fatal(err)
	}
	if err := stageLegacyCredentials(store, source); err != nil {
		t.Fatal(err)
	}
	var stage credentialStage
	if err := json.Unmarshal(store.value, &stage); err != nil {
		t.Fatal(err)
	}
	if stage.Version != 1 || stage.Tokens["synthetic-digest"] != "worker-1" || stage.Receipts["synthetic-receipt"].Target != "run-1" {
		t.Fatal("token and receipt were not staged together")
	}
	source.value = []byte(`{"tokens":{},"receipts":{}}`)
	if err := inspectLegacyCredentials(store, source); !errors.Is(err, ErrCredentialStageMismatch) {
		t.Fatalf("changed credentials: %v", err)
	}
}

func TestCredentialStageRejectsAmbiguousSource(t *testing.T) {
	cases := []string{
		`{"tokens":{},"Tokens":{}}`,
		`{"tokens":{"a":"w","a":"x"}}`,
		`{"tokens":{"a":"w","A":"x"}}`,
		`{"receipts":{"r":{"intent":"a","Intent":"b"}}}`,
		`{"tokens":{"\ud800":"w"}}`,
		`{"\ud800":{},"tokens":{}}`,
		`{"tokens":[],"receipts":{}}`,
		`{"tokens":{}} {}`,
	}
	for _, raw := range cases {
		if _, err := credentialStageBytes([]byte(raw)); err == nil {
			t.Fatal("ambiguous source was accepted")
		}
	}
	if _, err := credentialStageBytes([]byte("{\"tokens\":{\"\xff\":\"w\"}}")); err == nil {
		t.Fatal("invalid UTF-8 was accepted")
	}
}

func TestCredentialStageRejectsTooManyTopLevelFields(t *testing.T) {
	var source strings.Builder
	source.WriteByte('{')
	for i := 0; i < 513; i++ {
		if i > 0 {
			source.WriteByte(',')
		}
		source.WriteString(`"field-`)
		source.WriteString(strconv.Itoa(i))
		source.WriteString(`":null`)
	}
	source.WriteByte('}')
	if _, err := credentialStageBytes([]byte(source.String())); err == nil {
		t.Fatal("accepted excessive top-level fields")
	}
}

func TestCredentialStageLargeLegacyHistory(t *testing.T) {
	tokens := make(map[string]string)
	receipts := make(map[string]retryReceipt)
	for i := 0; i < 750; i++ {
		tokens[fmt.Sprintf("%064x", i)] = fmt.Sprintf("w-%032x", i)
	}
	for i := 0; i < 6500; i++ {
		receipts[fmt.Sprintf("%064x", i)] = retryReceipt{Intent: fmt.Sprintf("%064x", i), Target: fmt.Sprintf("r-%032x", i)}
	}
	raw, err := json.Marshal(credentialStage{Version: 1, Tokens: tokens, Receipts: receipts})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= 1<<20 {
		t.Fatal("fixture did not exceed former stage limit")
	}
	source := &credentialTestSource{value: raw, exists: true}
	store := &credentialTestStore{}
	if err := stageLegacyCredentials(store, source); err != nil {
		t.Fatal(err)
	}
	if err := inspectLegacyCredentials(store, source); err != nil {
		t.Fatal(err)
	}
	var stage credentialStage
	if err := json.Unmarshal(store.value, &stage); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stage.Tokens, tokens) || !reflect.DeepEqual(stage.Receipts, receipts) {
		t.Fatal("large history was changed or truncated")
	}
	if err := stageLegacyCredentials(store, source); err != nil {
		t.Fatal(err)
	}
}

func TestCredentialStageRejectsOversizeAtomically(t *testing.T) {
	large := strings.Repeat("x", 60000)
	tokens := make(map[string]string)
	receipts := make(map[string]retryReceipt)
	for i := 0; i < 141; i++ {
		tokens[fmt.Sprintf("%064x", i)] = large
		receipts[fmt.Sprintf("%064x", i)] = retryReceipt{Intent: "sample", Target: large}
	}
	raw, err := json.Marshal(credentialStage{Version: 1, Tokens: tokens, Receipts: receipts})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= credentialMigrationLimit {
		t.Fatal("fixture did not exceed store limit")
	}
	store := &credentialTestStore{}
	if err := stageLegacyCredentials(store, &credentialTestSource{value: raw, exists: true}); err == nil {
		t.Fatal("accepted oversize stage")
	}
	if store.exists || len(store.value) != 0 {
		t.Fatal("oversize stage wrote partial state")
	}
}

func TestCredentialStageDetectsChangedSourceAndUncertainty(t *testing.T) {
	source := &credentialTestSource{exists: true, value: []byte(`{"tokens":{"a":"worker"},"receipts":{}}`)}
	store := &credentialTestStore{beforeCommit: func() { source.value = []byte(`{"tokens":{"b":"worker"},"receipts":{}}`) }}
	if err := stageLegacyCredentials(store, source); !errors.Is(err, ErrCredentialSourceChanged) {
		t.Fatalf("source change: %v", err)
	}
	if err := inspectLegacyCredentials(store, source); !errors.Is(err, ErrCredentialStageMismatch) {
		t.Fatalf("changed stage: %v", err)
	}
	store = &credentialTestStore{err: privatestore.ErrWriteUncertain}
	if err := stageLegacyCredentials(store, source); !errors.Is(err, privatestore.ErrWriteUncertain) {
		t.Fatalf("uncertain write: %v", err)
	}
	store.err = privatestore.ErrTransactionRecoveryRequired
	if err := inspectLegacyCredentials(store, source); !errors.Is(err, privatestore.ErrTransactionRecoveryRequired) {
		t.Fatalf("pending recovery: %v", err)
	}
	if store.exists {
		t.Fatal("uncertain stage became a live record")
	}
}
