package workspacepolicy

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"agentcommander.network/hostkit/argumentdigest"
	"agentcommander/internal/authorization"
)

// Synthetic key and actor apply only to tests; no production principal,
// key lifecycle, request witness or service integration is implied.
type fixtureMutationBinder struct {
	keyID  string
	fail   error
	before func()
}

func (b *fixtureMutationBinder) KeyID() string { return b.keyID }
func (b *fixtureMutationBinder) Bind(ctx context.Context, binding MutationBinding) ([32]byte, error) {
	if b.before != nil {
		b.before()
	}
	if b.fail != nil {
		return [32]byte{}, b.fail
	}
	raw, err := json.Marshal(map[string]string{"replacement_sha256": hex.EncodeToString(binding.ReplacementSHA256[:])})
	if err != nil {
		return [32]byte{}, err
	}
	operation, err := json.Marshal(binding.Operation)
	if err != nil {
		return [32]byte{}, err
	}
	target, err := json.Marshal(binding.Target)
	if err != nil {
		return [32]byte{}, err
	}
	return argumentdigest.MACV1(b.keyID, bytes.Repeat([]byte{0x46}, 32), [][]byte{
		[]byte("fixture-policy-mutation-v1"), []byte(binding.InstanceID), []byte(binding.PolicyEpoch),
		[]byte(fmt.Sprint(binding.ExpectedRevision)), []byte(binding.OperationID), operation, []byte(binding.Actor.Kind), []byte(binding.Actor.ID), target,
	}, raw)
}

type fixtureReconciler struct {
	err  error
	seen ReconciliationState
}

func (f *fixtureReconciler) Confirm(ctx context.Context, state ReconciliationState) error {
	f.seen = state
	if f.err != nil {
		return f.err
	}
	return ctx.Err()
}

func witnessFixture(t *testing.T) (*MutationCoordinator, *Persisted, *Runtime, *testEvidenceSource, authorization.Request, MutationRequest) {
	t.Helper()
	policy, evidence, request := runtimeFixture(t)
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := policy.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Revision++
	snapshot.Workspaces[0].Grants = nil
	coordinator, err := NewMutationCoordinator(policy, &fixtureMutationBinder{keyID: "v1:fixture"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coordinator.Close() })
	if err := coordinator.EnableWitness(context.Background(), version); err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(policy, evidence)
	if err != nil {
		t.Fatal(err)
	}
	mutation := MutationRequest{OperationID: "revoke-1", Actor: authorization.Principal{Kind: "fixture", ID: "owner"}, Target: authorization.Target{WorkspaceID: "ws"}, Expected: version, Replacement: snapshot}
	return coordinator, policy, runtime, evidence, request, mutation
}

func TestMutationWitnessUpgradePreservesV1AndBlocksByDefault(t *testing.T) {
	policy, evidence, request := runtimeFixture(t)
	store := policy.store.(*memoryPolicyStore)
	before := bytes.Clone(store.raw)
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewMutationCoordinator(policy, &fixtureMutationBinder{keyID: "v1:fixture"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coordinator.Close() })
	runtime, err := NewRuntime(policy, evidence)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := runtime.Evaluate(context.Background(), request); err != nil || d.Outcome != authorization.Allow {
		t.Fatalf("direct V1 evaluation: %+v %v", d, err)
	}
	if decision, err := coordinator.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrReconciliationRequired) || decision.Outcome != authorization.Deny {
		t.Fatalf("unreconciled admission: %+v %v", decision, err)
	}
	if err := coordinator.EnableWitness(context.Background(), version); err != nil {
		t.Fatal(err)
	}
	if d, err := runtime.Evaluate(context.Background(), request); !errors.Is(err, ErrMutationWitnessRequired) || d.Outcome != authorization.Deny {
		t.Fatalf("direct V2 evaluation: %+v %v", d, err)
	}
	var old, upgraded policyDocument
	if err := json.Unmarshal(before, &old); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(store.raw, &upgraded); err != nil {
		t.Fatal(err)
	}
	if old.Version != 1 || upgraded.Version != 2 || old.Epoch != upgraded.Epoch || !bytes.Equal(old.Policy, upgraded.Policy) {
		t.Fatal("upgrade changed V1 policy or epoch")
	}
	if got, err := policy.CurrentVersion(); err != nil || got != version {
		t.Fatalf("upgrade changed version: %+v %v", got, err)
	}
	if err := coordinator.EnableWitness(context.Background(), version); !errors.Is(err, ErrMutationWitnessInitialized) {
		t.Fatalf("duplicate upgrade: %v", err)
	}
	snapshot, err := policy.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Revision++
	if err := policy.Replace(version, snapshot); !errors.Is(err, ErrMutationWitnessRequired) {
		t.Fatalf("direct V2 replacement: %v", err)
	}
	if err := coordinator.Reconcile(context.Background(), nil); !errors.Is(err, ErrReconciliationRequired) {
		t.Fatalf("nil witness: %v", err)
	}
	if err := coordinator.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	if decision, err := coordinator.Evaluate(context.Background(), runtime, request); err != nil || decision.Outcome != authorization.Allow {
		t.Fatalf("fixture admission: %+v %v", decision, err)
	}
	if _, err := NewMutationCoordinator(policy, &fixtureMutationBinder{keyID: "v1:fixture"}); !errors.Is(err, ErrMutationCoordinatorActive) {
		t.Fatalf("duplicate coordinator: %v", err)
	}
	if err := coordinator.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := NewMutationCoordinator(policy, &fixtureMutationBinder{keyID: "v1:fixture"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	if d, err := coordinator.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrMutationCoordinatorClosed) || d.Outcome != authorization.Deny {
		t.Fatalf("closed coordinator: %+v %v", d, err)
	}
	if decision, err := second.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrReconciliationRequired) || decision.Outcome != authorization.Deny {
		t.Fatalf("new coordinator trusted prior reconciliation: %+v %v", decision, err)
	}
}

func TestMutationWitnessExactReplayAndConflicts(t *testing.T) {
	c, policy, _, _, _, mutation := witnessFixture(t)
	ctx := context.Background()
	first, err := c.Apply(ctx, mutation)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Apply(ctx, mutation)
	if err != nil || second != first {
		t.Fatalf("exact replay: %+v %v", second, err)
	}
	if version, err := policy.CurrentVersion(); err != nil || version.Revision != 2 {
		t.Fatalf("replay reapplied: %+v %v", version, err)
	}
	changedActor := mutation
	changedActor.Actor.ID = "another-owner"
	changedTarget := mutation
	changedTarget.Target.WorkspaceID = "other"
	changedExpected := mutation
	changedExpected.Expected.Revision++
	changedExpected.Replacement.Revision++
	changedPolicy := mutation
	changedPolicy.Replacement = mutation.Replacement
	changedPolicy.Replacement.Principals = append([]Principal(nil), mutation.Replacement.Principals...)
	changedPolicy.Replacement.Principals[0].Active = false
	for _, candidate := range []MutationRequest{changedActor, changedTarget, changedExpected, changedPolicy} {
		if _, err := c.Apply(ctx, candidate); !errors.Is(err, ErrMutationConflict) {
			t.Fatalf("conflicting replay: %v", err)
		}
	}
	other := mutation
	other.OperationID = "new-id"
	if _, err := c.Apply(ctx, other); !errors.Is(err, authorization.ErrStaleRevision) {
		t.Fatalf("stale new operation: %v", err)
	}
}

func TestMutationWitnessOrdersDecisionAndRevocation(t *testing.T) {
	c, _, runtime, evidence, request, mutation := witnessFixture(t)
	if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	evidence.beforeCallback = func() { close(entered); <-release }
	type result struct {
		decision authorization.Decision
		err      error
	}
	decisions := make(chan result, 1)
	go func() { d, err := c.Evaluate(context.Background(), runtime, request); decisions <- result{d, err} }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("decision did not enter gate")
	}
	done := make(chan error, 1)
	go func() { _, err := c.Apply(context.Background(), mutation); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("mutation passed decision: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	first := <-decisions
	if first.err != nil || first.decision.Outcome != authorization.Allow {
		t.Fatalf("before revocation: %+v %v", first.decision, first.err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	evidence.mu.Lock()
	evidence.current.PolicyRevision = 2
	evidence.current.Generation++
	evidence.beforeCallback = nil
	evidence.mu.Unlock()
	second, err := c.Evaluate(context.Background(), runtime, request)
	if err != nil || second.Outcome != authorization.Deny {
		t.Fatalf("after revocation: %+v %v", second, err)
	}
}

func TestMutationWitnessFullAndCorruptFailClosed(t *testing.T) {
	c, policy, runtime, _, request, mutation := witnessFixture(t)
	store := policy.store.(*memoryPolicyStore)
	var doc policyDocument
	if err := json.Unmarshal(store.raw, &doc); err != nil {
		t.Fatal(err)
	}
	snapshot, err := policy.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Revision = mutationWitnessLimit + 1
	policyRaw, err := encodeStaticPolicy(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	doc.Policy = policyRaw
	for i := 0; i < mutationWitnessLimit; i++ {
		doc.Witness.Receipts = append(doc.Witness.Receipts, mutationWitnessReceipt{OperationID: fmt.Sprintf("op-%d", i), RequestTag: fmt.Sprintf("%064x", i), Revision: uint64(i + 2)})
	}
	store.raw, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	mutation.Expected.Revision = snapshot.Revision
	mutation.Replacement = snapshot
	mutation.Replacement.Revision++
	if _, err := c.Apply(context.Background(), mutation); !errors.Is(err, ErrMutationWitnessFull) {
		t.Fatalf("full witness: %v", err)
	}
	if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	store.raw = []byte(`{"version":2}`)
	if decision, err := c.Evaluate(context.Background(), runtime, request); err == nil || decision.Outcome != authorization.Deny {
		t.Fatalf("corrupt state: %+v %v", decision, err)
	}
}

type fixtureReconcileFunc func(context.Context, ReconciliationState) error

func (f fixtureReconcileFunc) Confirm(ctx context.Context, state ReconciliationState) error {
	return f(ctx, state)
}

func TestMutationWitnessFailureClosesAdmission(t *testing.T) {
	c, policy, runtime, _, request, mutation := witnessFixture(t)
	ctx := context.Background()
	if err := c.Reconcile(ctx, &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	binder := c.binder.(*fixtureMutationBinder)
	binder.fail = errors.New("binder unavailable")
	if _, err := c.Apply(ctx, mutation); err == nil {
		t.Fatal("failed binder accepted")
	}
	if d, err := c.Evaluate(ctx, runtime, request); !errors.Is(err, ErrReconciliationRequired) || d.Outcome != authorization.Deny {
		t.Fatalf("admission after binder failure: %+v %v", d, err)
	}
	binder.fail = nil
	if err := c.Reconcile(ctx, &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	if err := c.Reconcile(ctx, nil); !errors.Is(err, ErrReconciliationRequired) {
		t.Fatalf("nil reconciliation: %v", err)
	}
	if d, err := c.Evaluate(ctx, runtime, request); !errors.Is(err, ErrReconciliationRequired) || d.Outcome != authorization.Deny {
		t.Fatalf("admission after nil reconciliation: %+v %v", d, err)
	}
	if err := c.Reconcile(ctx, &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	store := policy.store.(*memoryPolicyStore)
	if err := c.Reconcile(ctx, fixtureReconcileFunc(func(_ context.Context, _ ReconciliationState) error {
		store.mu.Lock()
		defer store.mu.Unlock()
		store.raw = []byte(`{"version":2}`)
		return nil
	})); err == nil {
		t.Fatal("changed state accepted by reconciliation")
	}
	if d, err := c.Evaluate(ctx, runtime, request); !errors.Is(err, ErrReconciliationRequired) || d.Outcome != authorization.Deny {
		t.Fatalf("admission after changed state: %+v %v", d, err)
	}
}

func TestMutationCoordinatorCloseWaitsForEvaluation(t *testing.T) {
	c, policy, runtime, evidence, request, _ := witnessFixture(t)
	if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	impostor := &MutationCoordinator{policy: c.policy, binder: c.binder, keyID: c.keyID, ready: true}
	if d, err := impostor.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrMutationCoordinatorClosed) || d.Outcome != authorization.Deny {
		t.Fatalf("unregistered coordinator: %+v %v", d, err)
	}
	if err := impostor.Close(); !errors.Is(err, ErrMutationCoordinatorClosed) {
		t.Fatalf("unregistered close: %v", err)
	}
	otherPolicy, err := NewPersisted(policy.store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewMutationCoordinator(otherPolicy, &fixtureMutationBinder{keyID: "v1:fixture"}); !errors.Is(err, ErrMutationCoordinatorActive) {
		t.Fatalf("duplicate policy handle: %v", err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	evidence.beforeCallback = func() { close(entered); <-release }
	decisionDone := make(chan error, 1)
	go func() { _, err := c.Evaluate(context.Background(), runtime, request); decisionDone <- err }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("evaluation did not acquire gate")
	}
	closeStarted, closeDone := make(chan struct{}), make(chan error, 1)
	go func() { close(closeStarted); closeDone <- c.Close() }()
	<-closeStarted
	select {
	case err := <-closeDone:
		t.Fatalf("close passed active evaluation: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := NewMutationCoordinator(otherPolicy, &fixtureMutationBinder{keyID: "v1:fixture"}); !errors.Is(err, ErrMutationCoordinatorActive) {
		t.Fatalf("new coordinator before close: %v", err)
	}
	unblock()
	if err := <-decisionDone; err != nil {
		t.Fatal(err)
	}
	if err := <-closeDone; err != nil {
		t.Fatal(err)
	}
	next, err := NewMutationCoordinator(otherPolicy, &fixtureMutationBinder{keyID: "v1:fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	nextRuntime, err := NewRuntime(otherPolicy, evidence)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := next.Evaluate(context.Background(), nextRuntime, request); !errors.Is(err, ErrReconciliationRequired) || d.Outcome != authorization.Deny {
		t.Fatalf("replacement inherited admission: %+v %v", d, err)
	}
	if d, err := c.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrMutationCoordinatorClosed) || d.Outcome != authorization.Deny {
		t.Fatalf("closed handle admitted: %+v %v", d, err)
	}
}

func TestDirectRuntimeCannotCrossV2Upgrade(t *testing.T) {
	policy, evidence, request := runtimeFixture(t)
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(policy, evidence)
	if err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewMutationCoordinator(policy, &fixtureMutationBinder{keyID: "v1:fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer coordinator.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	evidence.beforeCallback = func() { close(entered); <-release }
	type result struct {
		decision authorization.Decision
		err      error
	}
	decisionDone := make(chan result, 1)
	go func() { d, err := runtime.Evaluate(context.Background(), request); decisionDone <- result{d, err} }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("V1 evaluation did not begin")
	}
	attempted, upgradeDone := make(chan struct{}), make(chan error, 1)
	go func() { close(attempted); upgradeDone <- coordinator.EnableWitness(context.Background(), version) }()
	<-attempted
	select {
	case err := <-upgradeDone:
		t.Fatalf("upgrade passed live policy view: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	first := <-decisionDone
	if first.err != nil || first.decision.Outcome != authorization.Allow {
		t.Fatalf("V1 decision: %+v %v", first.decision, first.err)
	}
	if err := <-upgradeDone; err != nil {
		t.Fatal(err)
	}
	d, err := runtime.Evaluate(context.Background(), request)
	if !errors.Is(err, ErrMutationWitnessRequired) || d.Outcome != authorization.Deny {
		t.Fatalf("V2 direct decision: %+v %v", d, err)
	}
}

type blockingReconciliationStore struct {
	PolicyStore
	block   bool
	entered chan struct{}
	release chan struct{}
}

func (s *blockingReconciliationStore) ReadEntry(name string, max int64) ([]byte, bool, error) {
	if s.block {
		close(s.entered)
		<-s.release
	}
	return s.PolicyStore.ReadEntry(name, max)
}

func TestMutationWitnessCancellationDuringFinalReconciliationRead(t *testing.T) {
	coordinator, policy, runtime, _, request, _ := witnessFixture(t)
	store := &blockingReconciliationStore{PolicyStore: policy.store, entered: make(chan struct{}), release: make(chan struct{})}
	policy.store = store
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var once sync.Once
	release := func() { once.Do(func() { close(store.release) }) }
	defer release()
	done := make(chan error, 1)
	go func() {
		done <- coordinator.Reconcile(ctx, fixtureReconcileFunc(func(context.Context, ReconciliationState) error {
			store.block = true
			return nil
		}))
	}()
	select {
	case <-store.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("reconciliation did not reach final policy read")
	}
	cancel()
	release()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled reconciliation: %v", err)
	}
	store.block = false
	decision, err := coordinator.Evaluate(context.Background(), runtime, request)
	if !errors.Is(err, ErrReconciliationRequired) || decision.Outcome != authorization.Deny {
		t.Fatalf("admission after canceled reconciliation: %+v %v", decision, err)
	}
}

type postUpdatePolicyStore struct {
	PolicyStore
	after func(error) error
}

func (s *postUpdatePolicyStore) UpdateAtomic(name string, limit int64, fn func([]byte, bool) ([]byte, error)) error {
	err := s.PolicyStore.UpdateAtomic(name, limit, fn)
	return s.after(err)
}

func TestMutationWitnessEnableCancellationAfterCommit(t *testing.T) {
	policy, evidence, request := runtimeFixture(t)
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	policy.store = &postUpdatePolicyStore{PolicyStore: policy.store, after: func(err error) error {
		if err == nil {
			cancel()
		}
		return err
	}}
	coordinator, err := NewMutationCoordinator(policy, &fixtureMutationBinder{keyID: "v1:fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer coordinator.Close()
	if err := coordinator.EnableWitness(ctx, version); !errors.Is(err, context.Canceled) {
		t.Fatalf("upgrade cancellation: %v", err)
	}
	raw, exists, err := policy.store.ReadEntry(policyRecord, policySizeLimit)
	if err != nil || !exists {
		t.Fatalf("upgrade record: %t %v", exists, err)
	}
	var doc policyDocument
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Version != 2 {
		t.Fatalf("committed upgrade missing: %+v %v", doc, err)
	}
	runtime, err := NewRuntime(policy, evidence)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := coordinator.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrReconciliationRequired) || d.Outcome != authorization.Deny {
		t.Fatalf("admission after canceled upgrade: %+v %v", d, err)
	}
}

func TestMutationWitnessRequestFailuresKeepAdmission(t *testing.T) {
	c, _, runtime, _, request, mutation := witnessFixture(t)
	if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	check := func(label string) {
		t.Helper()
		d, err := c.Evaluate(context.Background(), runtime, request)
		if err != nil || d.Outcome != authorization.Allow {
			t.Fatalf("%s: %+v %v", label, d, err)
		}
	}
	bad := request
	bad.Principal.ID = ""
	if _, err := c.Evaluate(context.Background(), runtime, bad); !errors.Is(err, authorization.ErrInvalidRequest) {
		t.Fatalf("invalid request: %v", err)
	}
	check("after invalid request")
	badEpoch := request
	badEpoch.PolicyEpoch = "00000000000000000000000000000000"
	if _, err := c.Evaluate(context.Background(), runtime, badEpoch); !errors.Is(err, authorization.ErrInvalidRequest) {
		t.Fatalf("invalid epoch: %v", err)
	}
	check("after invalid epoch")
	stale := request
	stale.ExpectedRevision = "999"
	if _, err := c.Evaluate(context.Background(), runtime, stale); !errors.Is(err, authorization.ErrStaleRevision) {
		t.Fatalf("stale request: %v", err)
	}
	check("after stale request")
	invalidMutation := mutation
	invalidMutation.OperationID = ""
	if _, err := c.Apply(context.Background(), invalidMutation); !errors.Is(err, authorization.ErrInvalidRequest) {
		t.Fatalf("invalid mutation: %v", err)
	}
	check("after invalid mutation")
	invalidPolicy := mutation
	invalidPolicy.Replacement = mutation.Replacement
	invalidPolicy.Replacement.Hosts = []Host{{ID: "volatile"}}
	if _, err := c.Apply(context.Background(), invalidPolicy); !errors.Is(err, ErrInvalidStoredPolicy) {
		t.Fatalf("invalid replacement: %v", err)
	}
	check("after invalid replacement")
	staleMutation := mutation
	staleMutation.Expected.Revision++
	staleMutation.Replacement.Revision++
	if _, err := c.Apply(context.Background(), staleMutation); !errors.Is(err, authorization.ErrStaleRevision) {
		t.Fatalf("stale mutation: %v", err)
	}
	check("after stale mutation")
}

func TestMutationWitnessEvidenceCancellationRequiresReconciliation(t *testing.T) {
	c, _, runtime, evidence, request, _ := witnessFixture(t)
	if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	evidence.beforeCallback = func() { close(entered); <-release }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		decision authorization.Decision
		err      error
	}
	done := make(chan result, 1)
	go func() { decision, err := c.Evaluate(ctx, runtime, request); done <- result{decision, err} }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("evaluation did not enter evidence")
	}
	cancel()
	unblock()
	got := <-done
	if got.decision.Outcome != authorization.Deny || !errors.Is(got.err, context.Canceled) || !errors.Is(got.err, authorization.ErrUnavailable) {
		t.Fatalf("canceled evidence: %+v %v", got.decision, got.err)
	}
	evidence.mu.Lock()
	evidence.beforeCallback = nil
	evidence.mu.Unlock()
	if decision, err := c.Evaluate(context.Background(), runtime, request); decision.Outcome != authorization.Deny || !errors.Is(err, ErrReconciliationRequired) {
		t.Fatalf("after uncertain cancellation: %+v %v", decision, err)
	}
	if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	if decision, err := c.Evaluate(context.Background(), runtime, request); decision.Outcome != authorization.Allow || err != nil {
		t.Fatalf("after reconciliation: %+v %v", decision, err)
	}
}

func TestMutationWitnessEvidenceAndUncertainWriteBlockAdmission(t *testing.T) {
	t.Run("stale evidence", func(t *testing.T) {
		c, _, runtime, evidence, request, _ := witnessFixture(t)
		if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
			t.Fatal(err)
		}
		evidence.mu.Lock()
		evidence.current.PolicyRevision++
		evidence.mu.Unlock()
		if _, err := c.Evaluate(context.Background(), runtime, request); !errors.Is(err, authorization.ErrStaleRevision) {
			t.Fatalf("stale evidence: %v", err)
		}
		evidence.mu.Lock()
		evidence.current.PolicyRevision--
		evidence.mu.Unlock()
		if _, err := c.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrReconciliationRequired) {
			t.Fatalf("stale evidence retained admission: %v", err)
		}
	})
	t.Run("uncertain commit", func(t *testing.T) {
		c, policy, runtime, _, request, mutation := witnessFixture(t)
		if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
			t.Fatal(err)
		}
		uncertain := errors.New("fixture uncertain write")
		policy.store = &postUpdatePolicyStore{PolicyStore: policy.store, after: func(err error) error {
			if err == nil {
				return uncertain
			}
			return err
		}}
		if _, err := c.Apply(context.Background(), mutation); !errors.Is(err, uncertain) {
			t.Fatalf("uncertain write: %v", err)
		}
		if _, err := c.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrReconciliationRequired) {
			t.Fatalf("uncertain write retained admission: %v", err)
		}
	})
	t.Run("combined stale and uncertainty", func(t *testing.T) {
		c, policy, runtime, _, request, mutation := witnessFixture(t)
		if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
			t.Fatal(err)
		}
		uncertain := errors.New("fixture store failure")
		policy.store = &postUpdatePolicyStore{PolicyStore: policy.store, after: func(err error) error { return errors.Join(err, uncertain) }}
		mutation.Expected.Revision++
		mutation.Replacement.Revision++
		if _, err := c.Apply(context.Background(), mutation); !errors.Is(err, authorization.ErrStaleRevision) || !errors.Is(err, uncertain) {
			t.Fatalf("combined failure: %v", err)
		}
		if _, err := c.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrReconciliationRequired) {
			t.Fatalf("combined failure retained admission: %v", err)
		}
	})
}

func TestMutationWitnessRejectsRawV1Downgrade(t *testing.T) {
	c, policy, runtime, _, request, _ := witnessFixture(t)
	if err := c.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	store := policy.store.(*memoryPolicyStore)
	store.mu.Lock()
	var doc policyDocument
	err := json.Unmarshal(store.raw, &doc)
	if err == nil {
		doc.Version, doc.Witness = 1, nil
		store.raw, err = json.Marshal(doc)
	}
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if d, err := c.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrMutationWitnessRequired) || d.Outcome != authorization.Deny {
		t.Fatalf("downgrade admitted: %+v %v", d, err)
	}
}

func TestMutationWitnessRejectsUnreconciledVersionInsideView(t *testing.T) {
	for _, changed := range []string{"revision", "epoch"} {
		t.Run(changed, func(t *testing.T) {
			coordinator, policy, runtime, evidence, request, _ := witnessFixture(t)
			if err := coordinator.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
				t.Fatal(err)
			}
			if request.ExpectedRevision != "" {
				t.Fatal("fixture must omit expected revision")
			}
			store := policy.store.(*memoryPolicyStore)
			store.mu.Lock()
			var doc policyDocument
			err := json.Unmarshal(store.raw, &doc)
			if err == nil && changed == "revision" {
				var snapshot Snapshot
				err = json.Unmarshal(doc.Policy, &snapshot)
				if err == nil {
					snapshot.Revision++
					doc.Policy, err = json.Marshal(snapshot)
					doc.Witness.Receipts = append(doc.Witness.Receipts, mutationWitnessReceipt{OperationID: "out-of-band", RequestTag: fmt.Sprintf("%064x", 1), Revision: snapshot.Revision})
				}
			} else if err == nil {
				doc.Epoch = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
			}
			if err == nil {
				store.raw, err = json.Marshal(doc)
			}
			store.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			// Keep live evidence aligned with the substituted record: denying
			// must depend on the reconciled policy version, not stale evidence.
			evidence.mu.Lock()
			if changed == "revision" {
				evidence.current.PolicyRevision++
			} else {
				evidence.current.PolicyEpoch = doc.Epoch
			}
			evidence.current.Generation++
			evidence.mu.Unlock()
			d, err := coordinator.Evaluate(context.Background(), runtime, request)
			if !errors.Is(err, authorization.ErrStaleRevision) || d.Outcome != authorization.Deny {
				t.Fatalf("unreconciled %s: %+v %v", changed, d, err)
			}
			if _, err := coordinator.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrReconciliationRequired) {
				t.Fatalf("unreconciled %s kept admission: %v", changed, err)
			}
		})
	}
}
