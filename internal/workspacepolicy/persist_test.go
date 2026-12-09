package workspacepolicy

import (
	"context"
	"errors"
	"sync"
	"testing"

	"agentcommander.network/hostkit/privatestore"
	"agentcommander/internal/authorization"
)

type memoryPolicyStore struct {
	mu  sync.Mutex
	raw []byte
	err error
	id  string
}

const testPolicyInstance = "0123456789abcdef0123456789abcdef"

func (s *memoryPolicyStore) InstanceID() (string, error) {
	if s.id != "" {
		return s.id, nil
	}
	return testPolicyInstance, nil
}

func (s *memoryPolicyStore) ReadEntry(_ string, _ int64) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, false, s.err
	}
	if s.raw == nil {
		return nil, false, nil
	}
	return append([]byte(nil), s.raw...), true, nil
}

func (s *memoryPolicyStore) UpdateAtomic(_ string, _ int64, fn func([]byte, bool) ([]byte, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	next, err := fn(append([]byte(nil), s.raw...), s.raw != nil)
	if err != nil {
		return err
	}
	s.raw = append([]byte(nil), next...)
	return nil
}

func (s *memoryPolicyStore) View(ctx context.Context, _ string, maxBytes int64, fn func([]byte, bool) error) error {
	if ctx == nil || fn == nil {
		return errors.New("context and callback are required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.err != nil {
		return s.err
	}
	if int64(len(s.raw)) > maxBytes {
		return errors.New("policy exceeds size limit")
	}
	err := fn(append([]byte(nil), s.raw...), s.raw != nil)
	if canceled := ctx.Err(); err != nil || canceled != nil {
		return &privatestore.ViewError{Callback: err, Context: canceled, Revalidated: true}
	}
	return nil
}

func TestPersistedPolicyExplicitEnrollmentAndRevocation(t *testing.T) {
	input, _, _, _ := fixture()
	store := &memoryPolicyStore{}
	policy, err := NewPersisted(store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := policy.Load(); !errors.Is(err, ErrPolicyNotInitialized) {
		t.Fatalf("missing policy: %v", err)
	}
	if err := policy.Initialize(input); err != nil {
		t.Fatal(err)
	}
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Initialize(input); !errors.Is(err, ErrPolicyAlreadyInitialized) {
		t.Fatalf("reinitialized: %v", err)
	}
	first, err := policy.Load()
	if err != nil || first.Revision != 1 || len(first.Workspaces[0].Grants) != 1 {
		t.Fatalf("initial policy: %+v %v", first, err)
	}
	input.Revision = 2
	input.Workspaces[0].Grants = nil
	if err := policy.Replace(version, input); err != nil {
		t.Fatal(err)
	}
	revoked, err := policy.Load()
	if err != nil || revoked.Revision != 2 || len(revoked.Workspaces[0].Grants) != 0 {
		t.Fatalf("revoked policy: %+v %v", revoked, err)
	}
	if err := policy.Replace(version, input); !errors.Is(err, authorization.ErrStaleRevision) {
		t.Fatalf("stale replace: %v", err)
	}
	loaded, err := policy.Load()
	if err != nil {
		t.Fatal(err)
	}
	loaded.Workspaces[0].ID = "modified"
	again, err := policy.Load()
	if err != nil || again.Workspaces[0].ID != "ws" {
		t.Fatalf("load mutated state: %+v %v", again, err)
	}
}

func TestPersistedPolicyRejectsInvalidAndVolatileEvidence(t *testing.T) {
	input, _, _, _ := fixture()
	for _, mutate := range []func(*Snapshot){
		func(s *Snapshot) { s.Revision = 0 },
		func(s *Snapshot) { s.Hosts = []Host{{ID: "host", Verified: true, Available: true}} },
		func(s *Snapshot) { s.Approvals = []Approval{{ID: "approval"}} },
		func(s *Snapshot) { s.Workspaces[0].ID = string([]byte{0xff}) },
	} {
		snapshot, _, _, _ := fixture()
		mutate(&snapshot)
		if _, err := encodeStaticPolicy(snapshot); err == nil {
			t.Fatal("accepted invalid or volatile policy")
		}
	}
	raw, err := encodeStaticPolicy(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{append(append([]byte(nil), raw...), ' '), []byte(`{"Revision":1,"Revision":2}`), {0xff}} {
		if _, err := decodeStaticPolicy(bad, input.InstanceID, input.PolicyEpoch); !errors.Is(err, ErrInvalidStoredPolicy) {
			t.Fatalf("accepted invalid policy: %v", err)
		}
	}
	store := &memoryPolicyStore{err: errors.New("storage unavailable")}
	policy, _ := NewPersisted(store)
	_, err = policy.Load()
	if !errors.Is(err, authorization.ErrUnavailable) {
		t.Fatalf("unavailable storage accepted: %v", err)
	}
}

func TestPersistedPolicyConcurrentWriters(t *testing.T) {
	input, _, _, _ := fixture()
	store := &memoryPolicyStore{}
	first, _ := NewPersisted(store)
	second, _ := NewPersisted(store)
	if err := first.Initialize(input); err != nil {
		t.Fatal(err)
	}
	version, err := first.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	input.Revision = 2
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, p := range []*Persisted{first, second} {
		wg.Add(1)
		go func(p *Persisted) { defer wg.Done(); <-start; results <- p.Replace(version, input) }(p)
	}
	close(start)
	wg.Wait()
	close(results)
	var success, stale int
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, authorization.ErrStaleRevision) {
			stale++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || stale != 1 {
		t.Fatalf("success %d stale %d", success, stale)
	}
}

func TestPersistedPolicyRejectsAnotherServiceInstance(t *testing.T) {
	input, _, _, _ := fixture()
	first := &memoryPolicyStore{}
	policy, err := NewPersisted(first)
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Initialize(input); err != nil {
		t.Fatal(err)
	}
	first.mu.Lock()
	raw := append([]byte(nil), first.raw...)
	first.mu.Unlock()
	other := &memoryPolicyStore{raw: raw, id: "fedcba9876543210fedcba9876543210"}
	policy, err = NewPersisted(other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := policy.Load(); !errors.Is(err, ErrInvalidStoredPolicy) {
		t.Fatalf("foreign service policy accepted: %v", err)
	}
}

func TestPersistedPolicyReinitializationUsesNewEpoch(t *testing.T) {
	input, _, _, _ := fixture()
	store := &memoryPolicyStore{}
	policy, err := NewPersisted(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Initialize(input); err != nil {
		t.Fatal(err)
	}
	old, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	// Simulate explicit owner recovery after the policy record was lost.
	store.mu.Lock()
	store.raw = nil
	store.mu.Unlock()
	if err := policy.Initialize(input); err != nil {
		t.Fatal(err)
	}
	current, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	if old.InstanceID != current.InstanceID || old.Revision != current.Revision || old.Epoch == current.Epoch {
		t.Fatalf("policy epoch not renewed: %+v %+v", old, current)
	}
	input.Revision = 2
	if err := policy.Replace(old, input); !errors.Is(err, authorization.ErrStaleRevision) {
		t.Fatalf("accepted old epoch: %v", err)
	}
}
