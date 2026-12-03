//go:build darwin || linux

package workspacepolicy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"agentcommander.network/hostkit/privatestore"
	"agentcommander/internal/authorization"
)

// These process interruptions exercise storage ordering, not power-loss
// durability or an external request witness. The parent retains a synthetic
// request and exact replacement solely so it can act as the test replay source.
func TestMutationWitnessInstanceStoreRestart(t *testing.T) {
	if state := os.Getenv("COMMANDER_POLICY_CRASH_STATE"); state != "" {
		stage, instance := os.Getenv("COMMANDER_POLICY_CRASH_STAGE"), os.Getenv("COMMANDER_POLICY_CRASH_INSTANCE")
		instancePath := filepath.Join(os.Getenv("HOME"), ".agent-commander", "security", "instances", instance)
		roots := func() ([]string, error) {
			if stage == "intent" {
				if _, err := os.Stat(filepath.Join(instancePath, ".transaction")); err == nil {
					os.Exit(21)
				}
			}
			if stage == "record" {
				raw, err := os.ReadFile(filepath.Join(instancePath, policyRecord))
				if err == nil && bytes.Contains(raw, []byte(`"Revision":2`)) {
					os.Exit(22)
				}
			}
			return nil, nil
		}
		store, err := privatestore.OpenInstanceStore(state, roots)
		if stage == "busy" {
			if errors.Is(err, privatestore.ErrStoreBusy) {
				os.Exit(24)
			}
			if err == nil {
				_ = store.Close()
			}
			t.Fatalf("second process store open: %v", err)
		}
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		policy, err := NewPersisted(store)
		if err != nil {
			t.Fatal(err)
		}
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
		binder := &fixtureMutationBinder{keyID: "v1:fixture"}
		if stage == "before" {
			binder.before = func() { os.Exit(20) }
		}
		coordinator, err := NewMutationCoordinator(policy, binder)
		if err != nil {
			t.Fatal(err)
		}
		_, err = coordinator.Apply(context.Background(), MutationRequest{OperationID: "revoke-crash", Actor: authorization.Principal{Kind: "fixture", ID: "owner"}, Target: authorization.Target{WorkspaceID: "ws"}, Expected: version, Replacement: snapshot})
		if err != nil {
			t.Fatal(err)
		}
		if stage == "committed" {
			os.Exit(23)
		}
		t.Fatalf("expected interruption at %s", stage)
		return
	}
	for _, stage := range []string{"before", "intent", "record", "committed"} {
		t.Run(stage, func(t *testing.T) { testMutationWitnessInstanceRestart(t, stage) })
	}
}

func testMutationWitnessInstanceRestart(t *testing.T, stage string) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	for _, path := range []string{home, state} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	roots := func() ([]string, error) { return nil, nil }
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
	store, err := privatestore.InitializeInstanceStore(state, roots)
	if err != nil {
		t.Fatal(err)
	}
	original, evidence, request := runtimeFixture(t)
	snapshot, err := original.Load()
	if err != nil {
		t.Fatal(err)
	}
	policy, err := NewPersisted(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Initialize(snapshot); err != nil {
		t.Fatal(err)
	}
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	binder := &fixtureMutationBinder{keyID: "v1:fixture"}
	coordinator, err := NewMutationCoordinator(policy, binder)
	if err != nil {
		t.Fatal(err)
	}
	if err := coordinator.EnableWitness(context.Background(), version); err != nil {
		t.Fatal(err)
	}
	if stage == "before" {
		if second, err := privatestore.OpenInstanceStore(state, roots); !errors.Is(err, privatestore.ErrStoreBusy) {
			if second != nil {
				_ = second.Close()
			}
			t.Fatalf("second in-process store: %v", err)
		}
		busy := exec.Command(os.Args[0], "-test.run=^TestMutationWitnessInstanceStoreRestart$")
		busy.Env = append(os.Environ(), "COMMANDER_POLICY_CRASH_STATE="+state, "COMMANDER_POLICY_CRASH_STAGE=busy", "COMMANDER_POLICY_CRASH_INSTANCE="+version.InstanceID)
		output, err := busy.CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 24 {
			t.Fatalf("second process store open: %v output: %s", err, output)
		}
	}
	snapshot, err = policy.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Revision++
	snapshot.Workspaces[0].Grants = nil
	mutation := MutationRequest{OperationID: "revoke-crash", Actor: authorization.Principal{Kind: "fixture", ID: "owner"}, Target: authorization.Target{WorkspaceID: "ws"}, Expected: version, Replacement: snapshot}
	raw, exists, err := store.ReadEntry(policyRecord, policySizeLimit)
	if err != nil || !exists {
		t.Fatalf("policy read: %t %v", exists, err)
	}
	var doc policyDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	policyRaw, err := encodeStaticPolicy(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	tag, err := binder.Bind(context.Background(), MutationBinding{InstanceID: version.InstanceID, PolicyEpoch: version.Epoch, ExpectedRevision: version.Revision, OperationID: mutation.OperationID, Operation: authorization.Operation{ID: "workspace.policy.replace", Version: 1, Action: "write"}, Actor: mutation.Actor, Target: mutation.Target, ReplacementSHA256: sha256.Sum256(policyRaw)})
	if err != nil {
		t.Fatal(err)
	}
	doc.Policy = policyRaw
	doc.Witness.Receipts = append(doc.Witness.Receipts, mutationWitnessReceipt{OperationID: mutation.OperationID, RequestTag: hex.EncodeToString(tag[:]), Revision: snapshot.Revision})
	replacement, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := coordinator.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMutationWitnessInstanceStoreRestart$")
	cmd.Env = append(os.Environ(), "COMMANDER_POLICY_CRASH_STATE="+state, "COMMANDER_POLICY_CRASH_STAGE="+stage, "COMMANDER_POLICY_CRASH_INSTANCE="+version.InstanceID)
	output, runErr := cmd.CombinedOutput()
	expectedCode := map[string]int{"before": 20, "intent": 21, "record": 22, "committed": 23}[stage]
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != expectedCode {
		t.Fatalf("interruption %s: %v output: %s", stage, runErr, output)
	}
	store, err = privatestore.OpenInstanceStore(state, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	pending, pendingExists, err := store.Pending()
	if err != nil || pendingExists != (stage == "intent" || stage == "record") {
		t.Fatalf("pending %s: %+v %t %v", stage, pending, pendingExists, err)
	}
	if pendingExists {
		if pending.InstanceID != version.InstanceID || pending.Record != policyRecord {
			t.Fatalf("unexpected transaction identity: %+v", pending)
		}
		if _, err := NewPersisted(store); !errors.Is(err, privatestore.ErrTransactionRecoveryRequired) {
			t.Fatalf("pending policy admitted: %v", err)
		}
		wrong := pending
		wrong.Record = "another-feature"
		if err := store.RecoverWithReplacement(wrong, replacement); !errors.Is(err, privatestore.ErrTransactionIdentityMismatch) {
			t.Fatalf("wrong transaction accepted: %v", err)
		}
		if err := store.RecoverWithReplacement(pending, []byte("different")); !errors.Is(err, privatestore.ErrTransactionConflict) {
			t.Fatalf("wrong bytes accepted: %v", err)
		}
		if err := store.RecoverWithReplacement(pending, replacement); err != nil {
			t.Fatalf("exact recovery: %v", err)
		}
	}
	policy, err = NewPersisted(store)
	if err != nil {
		t.Fatal(err)
	}
	coordinator, err = NewMutationCoordinator(policy, binder)
	if err != nil {
		t.Fatal(err)
	}
	defer coordinator.Close()
	evidence.current.InstanceID, evidence.current.PolicyEpoch = version.InstanceID, version.Epoch
	request.InstanceID, request.PolicyEpoch = version.InstanceID, version.Epoch
	runtime, err := NewRuntime(policy, evidence)
	if err != nil {
		t.Fatal(err)
	}
	if decision, err := coordinator.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrReconciliationRequired) || decision.Outcome != authorization.Deny {
		t.Fatalf("restart admission: %+v %v", decision, err)
	}
	receipt, err := coordinator.Apply(context.Background(), mutation)
	if err != nil || receipt.Version.Revision != snapshot.Revision {
		t.Fatalf("external replay: %+v %v", receipt, err)
	}
	replay, err := coordinator.Apply(context.Background(), mutation)
	if err != nil || replay != receipt {
		t.Fatalf("exact retry: %+v %v", replay, err)
	}
	if err := coordinator.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	evidence.current.PolicyRevision = snapshot.Revision
	evidence.current.Generation++
	if decision, err := coordinator.Evaluate(context.Background(), runtime, request); err != nil || decision.Outcome != authorization.Deny {
		t.Fatalf("revocation after %s: %+v %v", stage, decision, err)
	}
}

func TestMutationWitnessRealStoreOrdersDecisionAndRevocation(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	for _, path := range []string{home, state} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	roots := func() ([]string, error) { return nil, nil }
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
	store, err := privatestore.InitializeInstanceStore(state, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	original, evidence, request := runtimeFixture(t)
	snapshot, err := original.Load()
	if err != nil {
		t.Fatal(err)
	}
	policy, err := NewPersisted(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Initialize(snapshot); err != nil {
		t.Fatal(err)
	}
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewMutationCoordinator(policy, &fixtureMutationBinder{keyID: "v1:fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer coordinator.Close()
	if err := coordinator.EnableWitness(context.Background(), version); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	snapshot, err = policy.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Revision++
	snapshot.Workspaces[0].Grants = nil
	mutation := MutationRequest{OperationID: "revoke-concurrent", Actor: authorization.Principal{Kind: "fixture", ID: "owner"}, Target: authorization.Target{WorkspaceID: "ws"}, Expected: version, Replacement: snapshot}
	request.InstanceID, request.PolicyEpoch = version.InstanceID, version.Epoch
	evidence.current.InstanceID, evidence.current.PolicyEpoch = version.InstanceID, version.Epoch
	runtime, err := NewRuntime(policy, evidence)
	if err != nil {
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
	go func() {
		decision, err := coordinator.Evaluate(context.Background(), runtime, request)
		decisions <- result{decision, err}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("decision did not enter gate")
	}
	attempted, done := make(chan struct{}), make(chan error, 1)
	go func() { close(attempted); _, err := coordinator.Apply(context.Background(), mutation); done <- err }()
	<-attempted
	select {
	case err := <-done:
		t.Fatalf("revocation passed active admission: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	first := <-decisions
	if first.err != nil || first.decision.Outcome != authorization.Allow {
		t.Fatalf("before revocation: %+v %v", first.decision, first.err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("revocation remained blocked")
	}
	evidence.mu.Lock()
	evidence.current.PolicyRevision = snapshot.Revision
	evidence.current.Generation++
	evidence.beforeCallback = nil
	evidence.mu.Unlock()
	decision, err := coordinator.Evaluate(context.Background(), runtime, request)
	if err != nil || decision.Outcome != authorization.Deny {
		t.Fatalf("after revocation: %+v %v", decision, err)
	}
}

func TestMutationWitnessRealStoreUncertainWriteBlocksAdmission(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	for _, path := range []string{home, state} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	armed := false
	instance := ""
	roots := func() ([]string, error) {
		if armed {
			raw, err := os.ReadFile(filepath.Join(home, ".agent-commander", "security", "instances", instance, policyRecord))
			if err == nil && bytes.Contains(raw, []byte(`"Revision":2`)) {
				armed = false
				return nil, errors.New("injected placement validation failure")
			}
		}
		return nil, nil
	}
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
	store, err := privatestore.InitializeInstanceStore(state, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	original, evidence, request := runtimeFixture(t)
	snapshot, err := original.Load()
	if err != nil {
		t.Fatal(err)
	}
	policy, err := NewPersisted(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Initialize(snapshot); err != nil {
		t.Fatal(err)
	}
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	instance = version.InstanceID
	coordinator, err := NewMutationCoordinator(policy, &fixtureMutationBinder{keyID: "v1:fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer coordinator.Close()
	if err := coordinator.EnableWitness(context.Background(), version); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.Reconcile(context.Background(), &fixtureReconciler{}); err != nil {
		t.Fatal(err)
	}
	snapshot, err = policy.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Revision++
	snapshot.Workspaces[0].Grants = nil
	mutation := MutationRequest{OperationID: "revoke-uncertain", Actor: authorization.Principal{Kind: "fixture", ID: "owner"}, Target: authorization.Target{WorkspaceID: "ws"}, Expected: version, Replacement: snapshot}
	request.InstanceID, request.PolicyEpoch = version.InstanceID, version.Epoch
	evidence.current.InstanceID, evidence.current.PolicyEpoch = version.InstanceID, version.Epoch
	runtime, err := NewRuntime(policy, evidence)
	if err != nil {
		t.Fatal(err)
	}
	armed = true
	if _, err := coordinator.Apply(context.Background(), mutation); !errors.Is(err, privatestore.ErrWriteUncertain) || !errors.Is(err, privatestore.ErrTransactionRecoveryRequired) {
		t.Fatalf("real uncertain policy write: %v", err)
	}
	if _, exists, err := store.Pending(); err != nil || !exists {
		t.Fatalf("uncertain transaction missing: %t %v", exists, err)
	}
	if d, err := coordinator.Evaluate(context.Background(), runtime, request); !errors.Is(err, ErrReconciliationRequired) || d.Outcome != authorization.Deny {
		t.Fatalf("uncertain admission: %+v %v", d, err)
	}
}
