//go:build darwin || linux

package device

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander.network/hostkit/privatestore"
	"agentcommander.network/pilot/internal/devicekeys"
	"agentcommander.network/pilot/internal/identity"
)

func policyStageFixture(t *testing.T) (*Agent, *privatestore.InstanceStore, privatestore.CheckoutRoots, string) {
	t.Helper()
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
	t.Cleanup(func() { _ = store.Close() })
	keys, err := devicekeys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := keys.Public()
	if err != nil {
		t.Fatal(err)
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	relay := "https://relay.example"
	a := &Agent{
		cfg:      Config{Dir: checkout, Relay: relay, ServerID: "server-one", Pin: "sha256/test-pin"},
		identity: identity.Client{BaseURL: relay}, keys: keys,
		creds: credentials{Keys: keys, Session: identity.Session{User: "owner-one", Device: pub.Device,
			AccessToken: hex.EncodeToString(random[:]), ExpiresAt: time.Now().Add(time.Hour)}},
	}
	return a, store, roots, home
}

func TestStageCurrentPolicyProtectedRestartAndLegacySemantics(t *testing.T) {
	a, store, roots, _ := policyStageFixture(t)
	ctx := context.Background()
	if err := a.StageCurrentPolicy(ctx, store); !errors.Is(err, ErrPolicySourceMissing) {
		t.Fatalf("missing policy: %v", err)
	}
	path := a.policyPath(a.creds.Session.User)
	raw := []byte(" \n null \t")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.StageCurrentPolicy(ctx, store); err != nil {
		t.Fatal(err)
	}
	if err := a.StageCurrentPolicy(ctx, store); err != nil {
		t.Fatalf("idempotent stage: %v", err)
	}
	id, err := store.InstanceID()
	if err != nil {
		t.Fatal(err)
	}
	selection, err := a.selectPolicyStage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	name, expected, err := policyStageRecord(selection.binding(id), raw)
	if err != nil {
		t.Fatal(err)
	}
	staged, exists, err := store.ReadEntry(name, policyStageLimit)
	if err != nil || !exists || !bytes.Equal(staged, expected) {
		t.Fatalf("stored stage missing or changed: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = privatestore.OpenInstanceStore(a.cfg.Dir, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := a.InspectCurrentPolicy(ctx, store); err != nil {
		t.Fatalf("restart inspection: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, raw) {
		t.Fatal("legacy policy changed")
	}
	entries, err := os.ReadDir(a.cfg.Dir)
	if err != nil || len(entries) != 2 || entries[0].Name() != ".git" || entries[1].Name() != filepath.Base(path) {
		t.Fatalf("unexpected checkout entries: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"Grants":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.InspectCurrentPolicy(ctx, store); !errors.Is(err, ErrPolicyStageMismatch) {
		t.Fatalf("changed source: %v", err)
	}
	if err := a.StageCurrentPolicy(ctx, store); !errors.Is(err, ErrPolicyStageMismatch) {
		t.Fatalf("changed source replaced stage: %v", err)
	}
}

func TestStageCurrentPolicyRejectsWrongInstanceAndIdentity(t *testing.T) {
	a, store, roots, _ := policyStageFixture(t)
	if err := os.WriteFile(a.policyPath(a.creds.Session.User), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(a.cfg.Dir), "other")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	otherStore, err := privatestore.InitializeInstanceStore(other, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer otherStore.Close()
	if err := a.StageCurrentPolicy(context.Background(), otherStore); !errors.Is(err, privatestore.ErrInstanceReplaced) {
		t.Fatalf("wrong instance: %v", err)
	}
	if err := a.StageCurrentPolicy(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	previous := a.creds.Session
	a.creds.Session.User = "owner-two"
	if err := a.InspectCurrentPolicy(context.Background(), store); !errors.Is(err, ErrPolicySourceMissing) {
		t.Fatalf("different user selected another stage: %v", err)
	}
	a.creds.Session = previous
	a.creds.Session.Device = "wrong-device"
	if err := a.StageCurrentPolicy(context.Background(), store); !errors.Is(err, ErrPolicyStageIdentity) {
		t.Fatalf("wrong device: %v", err)
	}
	a.creds.Session = previous
	a.creds.Session.User = string([]byte{0xff})
	if err := a.StageCurrentPolicy(context.Background(), store); !errors.Is(err, ErrPolicyStageIdentity) {
		t.Fatalf("malformed user should fail before file lookup: %v", err)
	}
	a.creds.Session = previous
	a.cfg.Roots = x509.NewCertPool()
	if err := a.StageCurrentPolicy(context.Background(), store); !errors.Is(err, ErrPolicyStageIdentity) {
		t.Fatalf("custom roots should be unavailable: %v", err)
	}
	a.cfg.Roots = nil
	previousDir := a.cfg.Dir
	a.cfg.Dir = "/" + string([]byte{0xff})
	if err := a.StageCurrentPolicy(context.Background(), store); !errors.Is(err, ErrPolicyStageIdentity) {
		t.Fatalf("malformed device directory: %v", err)
	}
	a.cfg.Dir = previousDir
	a.identity.BaseURL = "https://other.example"
	if err := a.StageCurrentPolicy(context.Background(), store); !errors.Is(err, ErrPolicyStageIdentity) {
		t.Fatalf("changed relay client: %v", err)
	}
}

type policyStageMemoryStore struct {
	raw          []byte
	exists       bool
	beforeCommit func()
}

func (s *policyStageMemoryStore) ReadEntry(string, int64) ([]byte, bool, error) {
	return bytes.Clone(s.raw), s.exists, nil
}
func (s *policyStageMemoryStore) UpdateAtomic(_ string, _ int64, update func([]byte, bool) ([]byte, error)) error {
	raw, err := update(s.raw, s.exists)
	if err != nil {
		return err
	}
	if s.beforeCommit != nil {
		s.beforeCommit()
	}
	s.raw, s.exists = bytes.Clone(raw), true
	return nil
}

type policyStageMemorySource struct{ raw []byte }

func (s *policyStageMemorySource) ReadEntry(string, int64) ([]byte, bool, error) {
	return bytes.Clone(s.raw), true, nil
}

func TestPolicyStageDetectsSourceChangeDuringWrite(t *testing.T) {
	source := &policyStageMemorySource{raw: []byte(`{}`)}
	store := &policyStageMemoryStore{beforeCommit: func() { source.raw = []byte(`{"Resources":[]}`) }}
	binding := policyStageBinding{Version: 1, InstanceID: "instance", Relay: "https://relay.example", User: "owner", Device: "device"}
	if err := stagePolicyCopy(store, source, "policy-source.json", binding); !errors.Is(err, ErrPolicySourceChanged) {
		t.Fatalf("changed source: %v", err)
	}
	if !store.exists {
		t.Fatal("fixture did not exercise a committed but unverified stage")
	}
}

func TestPolicyStageRejectsExistingRecordCollision(t *testing.T) {
	source := &policyStageMemorySource{raw: []byte(`{}`)}
	original := []byte("another feature's data")
	store := &policyStageMemoryStore{raw: bytes.Clone(original), exists: true}
	binding := policyStageBinding{Version: 1, InstanceID: "instance", Relay: "https://relay.example", User: "owner", Device: "device"}
	if err := stagePolicyCopy(store, source, "policy-source.json", binding); !errors.Is(err, ErrPolicyStageMismatch) {
		t.Fatalf("conflicting existing record: %v", err)
	}
	if !bytes.Equal(store.raw, original) {
		t.Fatal("stage replaced another record")
	}
	name, _, err := policyStageRecord(binding, source.raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := stagePolicyCopy(&policyStageMemoryStore{}, source, name, binding); !errors.Is(err, ErrPolicyStageIdentity) {
		t.Fatalf("source and target name collision: %v", err)
	}
}

func TestPolicyStageRechecksSessionWithoutHoldingDeviceLock(t *testing.T) {
	a, store, _, _ := policyStageFixture(t)
	if err := os.WriteFile(a.policyPath(a.creds.Session.User), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	var armed atomic.Bool
	roots := func() ([]string, error) {
		if armed.Swap(false) {
			a.mu.Lock()
			a.creds.Session.User = "changed-user"
			a.mu.Unlock()
		}
		return []string{a.cfg.Dir}, nil
	}
	store, err := privatestore.OpenInstanceStore(a.cfg.Dir, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	armed.Store(true)
	if err := a.StageCurrentPolicy(context.Background(), store); !errors.Is(err, ErrPolicySourceChanged) {
		t.Fatalf("session changed during store access: %v", err)
	}
}

func TestPolicyStageRejectsUnsafeSourceAndUnavailableInventory(t *testing.T) {
	a, store, _, _ := policyStageFixture(t)
	path := a.policyPath(a.creds.Session.User)
	other := filepath.Join(filepath.Dir(a.cfg.Dir), "other-policy")
	if err := os.WriteFile(other, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path); err != nil {
		t.Fatal(err)
	}
	if err := a.StageCurrentPolicy(context.Background(), store); err == nil {
		t.Fatal("accepted a symlinked source")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(other, path); err != nil {
		t.Fatal(err)
	}
	if err := a.StageCurrentPolicy(context.Background(), store); err == nil {
		t.Fatal("accepted a multiply linked source")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	var fail atomic.Bool
	roots := func() ([]string, error) {
		if fail.Load() {
			return nil, errors.New("inventory unavailable")
		}
		return []string{a.cfg.Dir}, nil
	}
	store, err := privatestore.OpenInstanceStore(a.cfg.Dir, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	fail.Store(true)
	if err := a.StageCurrentPolicy(context.Background(), store); err == nil {
		t.Fatal("accepted unavailable inventory")
	}
	fail.Store(false)
	if err := a.InspectCurrentPolicy(context.Background(), store); !errors.Is(err, ErrPolicyStageMissing) {
		t.Fatalf("unavailable inventory wrote a stage: %v", err)
	}
}

func TestPolicyStageRechecksSessionAfterWrite(t *testing.T) {
	a, store, _, home := policyStageFixture(t)
	if err := os.WriteFile(a.policyPath(a.creds.Session.User), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := store.InstanceID()
	if err != nil {
		t.Fatal(err)
	}
	selection, err := a.selectPolicyStage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	name, _, err := policyStageRecord(selection.binding(id), []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	stagePath := filepath.Join(home, ".agent-commander", "security", "instances", id, name)
	var armed, changed atomic.Bool
	roots := func() ([]string, error) {
		if armed.Load() {
			if _, err := os.Lstat(stagePath); err == nil && armed.Swap(false) {
				a.mu.Lock()
				a.creds.Session.User = "changed-user"
				a.mu.Unlock()
				changed.Store(true)
			}
		}
		return []string{a.cfg.Dir}, nil
	}
	store, err = privatestore.OpenInstanceStore(a.cfg.Dir, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	armed.Store(true)
	if err := a.StageCurrentPolicy(context.Background(), store); !errors.Is(err, ErrPolicySourceChanged) || !changed.Load() {
		t.Fatalf("post-write session change was not detected: %v", err)
	}
	a.mu.Lock()
	a.creds.Session = selection.session
	a.mu.Unlock()
	if err := a.InspectCurrentPolicy(context.Background(), store); err != nil {
		t.Fatalf("changed-session check lost the non-authoritative stage: %v", err)
	}
}

func TestRecoverCurrentPolicyStageAcrossRestart(t *testing.T) {
	a, store, _, home := policyStageFixture(t)
	ctx := context.Background()
	path := a.policyPath(a.creds.Session.User)
	raw := []byte("{\n  \"Grants\": []\n}\n")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	instanceID, err := store.InstanceID()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	// Fault only after the protected intent appears, using the inventory guard
	// rather than changing the shared store or writing into the checkout.
	intent := filepath.Join(home, ".agent-commander", "security", "instances", instanceID, ".transaction")
	var armed, triggered atomic.Bool
	roots := func() ([]string, error) {
		if armed.Load() {
			if _, err := os.Lstat(intent); err == nil {
				triggered.Store(true)
				return nil, errors.New("injected inventory failure")
			}
		}
		return []string{a.cfg.Dir}, nil
	}
	store, err = privatestore.OpenInstanceStore(a.cfg.Dir, roots)
	if err != nil {
		t.Fatal(err)
	}
	armed.Store(true)
	stageErr := a.StageCurrentPolicy(ctx, store)
	armed.Store(false)
	if stageErr == nil || !triggered.Load() {
		t.Fatalf("pending-intent failure was not exercised: %v", stageErr)
	}
	pending, exists, err := store.Pending()
	if err != nil || !exists {
		t.Fatalf("missing pending operation: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = privatestore.OpenInstanceStore(a.cfg.Dir, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	wrong := pending
	wrong.OperationID = "different-operation"
	if err := a.RecoverCurrentPolicyStage(ctx, store, wrong); !errors.Is(err, privatestore.ErrTransactionIdentityMismatch) {
		t.Fatalf("wrong pending identity: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"Resources":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.RecoverCurrentPolicyStage(ctx, store, pending); !errors.Is(err, privatestore.ErrTransactionConflict) {
		t.Fatalf("changed replacement recovered: %v", err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.RecoverCurrentPolicyStage(ctx, store, pending); err != nil {
		t.Fatalf("exact recovery: %v", err)
	}
	if err := a.InspectCurrentPolicy(ctx, store); err != nil {
		t.Fatalf("recovered stage: %v", err)
	}
}
