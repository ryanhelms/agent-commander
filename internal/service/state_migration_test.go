package service

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agentcommander.network/hostkit/privatestore"
)

func newServiceStateStageTestStore(t *testing.T, checkout string) *privatestore.InstanceStore {
	t.Helper()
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
	return store
}

func TestServiceStateStageExactBytesAndValidation(t *testing.T) {
	raw := []byte(" \n{\"Tokens\":null,\"runs\":[],\"future\":{\"new\":null},\"projects\":null}\n")
	source := &credentialTestSource{exists: true, value: raw}
	store := &credentialTestStore{}
	if err := stageLegacyServiceState(store, source); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(store.value, raw) {
		t.Fatal("snapshot bytes changed")
	}
	if err := inspectLegacyServiceState(store, source); err != nil {
		t.Fatal(err)
	}
	if err := stageLegacyServiceState(store, source); err != nil {
		t.Fatal(err)
	}
	source.value = append(bytes.Clone(raw), ' ')
	if err := stageLegacyServiceState(store, source); !errors.Is(err, ErrServiceStateStageMismatch) {
		t.Fatalf("different stage: %v", err)
	}
	if err := inspectLegacyServiceState(store, source); !errors.Is(err, ErrServiceStateStageMismatch) {
		t.Fatalf("different source: %v", err)
	}
	for _, invalid := range []string{`null`, `{"runs":"private-value"}`, `{"runs":[],"Runs":[]}`, `{"tokens":{"a":"x","a":"y"}}`, `{} {}`} {
		source.value = []byte(invalid)
		if _, err := readLegacyServiceState(source); err == nil || strings.Contains(err.Error(), "private-value") {
			t.Fatalf("invalid source was accepted or leaked: %v", err)
		}
	}
	source.exists = false
	if _, err := readLegacyServiceState(source); !errors.Is(err, ErrServiceStateSourceMissing) {
		t.Fatalf("missing: %v", err)
	}
}

func TestServiceStateStageBounds(t *testing.T) {
	raw := append([]byte(`{"runs":[]}`), bytes.Repeat([]byte(" "), serviceStateMigrationLimit-len(`{"runs":[]}`))...)
	source := &credentialTestSource{exists: true, value: raw}
	store := &credentialTestStore{}
	if err := stageLegacyServiceState(store, source); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(store.value, raw) {
		t.Fatal("boundary bytes changed")
	}
	source.value = append(raw, ' ')
	if _, err := readLegacyServiceState(source); err == nil {
		t.Fatal("oversized source accepted")
	}
}

func TestServiceStateStageRejectsNullStartupRecords(t *testing.T) {
	for _, raw := range []string{
		`{"projects":[null]}`,
		`{"runs":[null]}`,
		`{"runs":[{"workers":[null]}]}`,
		`{"runs":[{"requests":[null]}]}`,
		`{"runs":[{"integrations":[null]}]}`,
	} {
		source := &credentialTestSource{exists: true, value: []byte(raw)}
		store := &credentialTestStore{}
		if err := stageLegacyServiceState(store, source); err == nil {
			t.Fatalf("accepted a null startup record: %s", raw)
		}
		if store.exists {
			t.Fatal("invalid state was persisted")
		}
	}
	// Empty historical fields and optional pointer values remain compatible.
	raw := []byte(`{"projects":[{}],"runs":[{"workers":[{"control":null}],"requests":[{}],"integrations":[{}]}],"future":[null]}`)
	source := &credentialTestSource{exists: true, value: raw}
	store := &credentialTestStore{}
	if err := stageLegacyServiceState(store, source); err != nil {
		t.Fatalf("accepted legacy shapes should remain stageable: %v", err)
	}
	if !bytes.Equal(store.value, raw) {
		t.Fatal("legacy bytes changed")
	}
}

func TestServiceStateStageSourceChange(t *testing.T) {
	source := &credentialTestSource{exists: true, value: []byte(`{"runs":[]}`)}
	store := &credentialTestStore{beforeCommit: func() { source.value = []byte(`{"runs":[],"other":true}`) }}
	if err := stageLegacyServiceState(store, source); !errors.Is(err, ErrServiceStateSourceChanged) {
		t.Fatalf("source change: %v", err)
	}
	if !store.exists {
		t.Fatal("post-write error did not preserve committed stage")
	}
	if err := inspectLegacyServiceState(store, source); !errors.Is(err, ErrServiceStateStageMismatch) {
		t.Fatalf("inspection: %v", err)
	}
}

func TestServiceStateStageDoesNotWriteInCheckout(t *testing.T) {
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
	raw := []byte(`{"runs":[],"future":{"x":null}}`)
	if err := os.WriteFile(filepath.Join(checkout, "state.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	store := newServiceStateStageTestStore(t, checkout)
	defer store.Close()
	if err := StageLegacyServiceState(store, checkout); err != nil {
		t.Fatal(err)
	}
	if err := InspectLegacyServiceState(store, checkout); err != nil {
		t.Fatal(err)
	}
	got, exists, err := store.ReadEntry(serviceStateMigrationRecord, serviceStateMigrationLimit)
	if err != nil || !exists || !bytes.Equal(got, raw) {
		t.Fatal("protected snapshot differs")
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
		t.Fatal("unexpected checkout write")
	}
}
