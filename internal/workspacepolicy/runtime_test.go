package workspacepolicy

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"agentcommander.network/hostkit/privatestore"
	"agentcommander/internal/authorization"
)

type testEvidenceSource struct {
	mu             sync.Mutex
	current        LiveEvidence
	err            error
	beforeCallback func()
}

func (s *testEvidenceSource) WithSnapshot(ctx context.Context, _ PolicyVersion, callback func(LiveEvidence) error) error {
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
	if s.beforeCallback != nil {
		s.beforeCallback()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := callback(s.current); err != nil {
		return err
	}
	return ctx.Err()
}

func TestRuntimeLocksPolicyAndEvidenceThroughEvaluation(t *testing.T) {
	policy, source, request := runtimeFixture(t)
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
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	source.beforeCallback = func() { close(entered); <-release }
	runtime, _ := NewRuntime(policy, source)
	type result struct {
		decision authorization.Decision
		err      error
	}
	evaluated := make(chan result, 1)
	go func() { got, err := runtime.Evaluate(context.Background(), request); evaluated <- result{got, err} }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("evaluation did not hold both gates")
	}
	store := policy.store.(*memoryPolicyStore)
	if store.mu.TryLock() {
		store.mu.Unlock()
		t.Fatal("policy lock not held during evidence callback")
	}
	if source.mu.TryLock() {
		source.mu.Unlock()
		t.Fatal("evidence lock not held during evidence callback")
	}
	policyAttempt, evidenceAttempt := make(chan struct{}), make(chan struct{})
	policyDone, evidenceDone := make(chan error, 1), make(chan struct{})
	go func() { close(policyAttempt); policyDone <- policy.Replace(version, snapshot) }()
	go func() {
		close(evidenceAttempt)
		source.mu.Lock()
		source.current.PolicyRevision = snapshot.Revision
		source.current.Generation++
		source.current.Principals[0].Active = false
		source.beforeCallback = nil
		source.mu.Unlock()
		close(evidenceDone)
	}()
	<-policyAttempt
	<-evidenceAttempt
	select {
	case err := <-policyDone:
		t.Fatalf("policy writer passed evaluation: %v", err)
	default:
	}
	select {
	case <-evidenceDone:
		t.Fatal("evidence writer passed evaluation")
	default:
	}
	unblock()
	first := <-evaluated
	if first.err != nil || first.decision.Outcome != authorization.Allow {
		t.Fatalf("pre-revocation evaluation: %+v %v", first.decision, first.err)
	}
	if err := <-policyDone; err != nil {
		t.Fatal(err)
	}
	<-evidenceDone
	got, err := runtime.Evaluate(context.Background(), request)
	if err != nil || got.Outcome != authorization.Deny {
		t.Fatalf("revoked policy/evidence: %+v %v", got, err)
	}
}

func TestRuntimeRejectsExpiryBeforeEvaluationCallback(t *testing.T) {
	for _, mode := range []string{"approval", "provider"} {
		t.Run(mode, func(t *testing.T) {
			policy, source, request := runtimeFixture(t)
			version, err := policy.CurrentVersion()
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := policy.Load()
			if err != nil {
				t.Fatal(err)
			}
			snapshot.Revision++
			if mode == "approval" {
				snapshot.Operations[0].ApprovalRequired = true
			} else {
				snapshot.Operations[0].Provider = ProviderRequired
				snapshot.Operations[0].ProviderAction = "read_metadata"
			}
			if err := policy.Replace(version, snapshot); err != nil {
				t.Fatal(err)
			}
			source.current.PolicyRevision = snapshot.Revision
			source.current.Generation++
			expires := time.Now().Add(100 * time.Millisecond)
			if mode == "approval" {
				request.ApprovalID, request.ExpectedRevision = "approval", "2"
				source.current.Approvals = []Approval{{ID: "approval", InstanceID: request.InstanceID, PolicyEpoch: request.PolicyEpoch, Principal: request.Principal, Execution: request.Execution, Target: request.Target, Operation: request.Operation, ArgumentsDigest: request.ArgumentsDigest, Revision: 2, ExpiresAt: expires, Approved: true}}
			} else {
				source.current.ProviderCapabilities = []ProviderCapability{{Principal: request.Principal, Identity: snapshot.Attachments[0].Identity, Action: "read_metadata", Verified: true, Active: true, ExpiresAt: expires}}
			}
			source.beforeCallback = func() {
				if delay := time.Until(expires); delay > 0 {
					time.Sleep(delay)
				}
			}
			runtime, _ := NewRuntime(policy, source)
			got, err := runtime.Evaluate(context.Background(), request)
			if err != nil || got.Outcome != authorization.Deny {
				t.Fatalf("expired evidence allowed: %+v %v", got, err)
			}
		})
	}
}

func runtimeFixture(t *testing.T) (*Persisted, *testEvidenceSource, authorization.Request) {
	t.Helper()
	snapshot, request, _, _ := executionFixture()
	request.InstanceID = testPolicyInstance
	identity := RepositoryIdentity{ContractVersion: 1, ProviderID: "example.scm", InstanceID: "provider", RepositoryID: "42"}
	var attachments []AttachmentEvidence
	for i := range snapshot.Attachments {
		snapshot.Attachments[i].Identity = identity
		snapshot.Attachments[i].IdentityVerified = true
		attachments = append(attachments, AttachmentEvidence{ID: snapshot.Attachments[i].ID, ProjectID: snapshot.Attachments[i].ProjectID, Identity: identity, Verified: true, Active: true})
	}
	evidence := LiveEvidence{InstanceID: testPolicyInstance, Generation: 1, PolicyRevision: 1, Principals: append([]Principal(nil), snapshot.Principals...), Attachments: attachments, Hosts: snapshot.Hosts, Runs: snapshot.Runs, Workers: snapshot.Workers}
	snapshot.Hosts, snapshot.Runs, snapshot.Workers = nil, nil, nil
	policy, err := NewPersisted(&memoryPolicyStore{})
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
	request.PolicyEpoch = version.Epoch
	evidence.PolicyEpoch = version.Epoch
	return policy, &testEvidenceSource{current: evidence}, request
}

func TestRuntimeRequiresCurrentPrincipalAttachmentAndWorker(t *testing.T) {
	policy, source, request := runtimeFixture(t)
	runtime, err := NewRuntime(policy, source)
	if err != nil {
		t.Fatal(err)
	}
	got, err := runtime.Evaluate(context.Background(), request)
	if err != nil || got.Outcome != authorization.Allow {
		t.Fatalf("expected allow: %+v %v", got, err)
	}
	for _, change := range []func(*LiveEvidence){
		func(e *LiveEvidence) { e.Principals = nil },
		func(e *LiveEvidence) { e.Attachments = nil },
		func(e *LiveEvidence) { e.Workers = nil },
		func(e *LiveEvidence) { e.Attachments = append(e.Attachments, e.Attachments[0]) },
	} {
		freshPolicy, fresh, req := runtimeFixture(t)
		change(&fresh.current)
		runtime, _ := NewRuntime(freshPolicy, fresh)
		got, _ := runtime.Evaluate(context.Background(), req)
		if got.Outcome != authorization.Deny {
			t.Fatalf("missing or duplicate evidence allowed: %+v", got)
		}
	}
	wrong := request
	wrong.InstanceID = "different"
	if got, err := runtime.Evaluate(context.Background(), wrong); got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrInvalidRequest) {
		t.Fatalf("wrong instance: %+v %v", got, err)
	}
	wrong = request
	wrong.PolicyEpoch = "different"
	if got, err := runtime.Evaluate(context.Background(), wrong); got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrInvalidRequest) {
		t.Fatalf("wrong epoch: %+v %v", got, err)
	}
}

func TestRuntimeRejectsMismatchedEvidenceBinding(t *testing.T) {
	for _, change := range []func(*LiveEvidence){
		func(e *LiveEvidence) { e.InstanceID = "another-instance" },
		func(e *LiveEvidence) { e.PolicyEpoch = "another-epoch" },
		func(e *LiveEvidence) { e.PolicyRevision++ },
		func(e *LiveEvidence) { e.Generation = 0 },
	} {
		policy, source, request := runtimeFixture(t)
		change(&source.current)
		runtime, _ := NewRuntime(policy, source)
		if got, err := runtime.Evaluate(context.Background(), request); got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrStaleRevision) {
			t.Fatalf("mismatched evidence: %+v %v", got, err)
		}
	}
	policy, source, request := runtimeFixture(t)
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	static, err := policy.Load()
	if err != nil {
		t.Fatal(err)
	}
	static.Revision++
	if err := policy.Replace(version, static); err != nil {
		t.Fatal(err)
	}
	runtime, _ := NewRuntime(policy, source)
	if got, err := runtime.Evaluate(context.Background(), request); got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrStaleRevision) {
		t.Fatalf("evidence from prior policy: %+v %v", got, err)
	}
}

func TestRuntimeRejectsMissingEvidenceAndCancellation(t *testing.T) {
	policy, source, request := runtimeFixture(t)
	runtime, err := NewRuntime(policy, source)
	if err != nil {
		t.Fatal(err)
	}
	source.err = errors.New("provider unavailable")
	got, err := runtime.Evaluate(context.Background(), request)
	if got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrUnavailable) {
		t.Fatalf("unavailable evidence: %+v %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err = runtime.Evaluate(ctx, request)
	if got.Outcome != authorization.Deny || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled evaluation: %+v %v", got, err)
	}
	policy, source, request = runtimeFixture(t)
	runtime, _ = NewRuntime(policy, source)
	ctx, cancel = context.WithCancel(context.Background())
	source.beforeCallback = cancel
	got, err = runtime.Evaluate(ctx, request)
	if got.Outcome != authorization.Deny || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled while obtaining evidence: %+v %v", got, err)
	}
	policy, source, request = runtimeFixture(t)
	store := policy.store.(*memoryPolicyStore)
	store.mu.Lock()
	store.err = privatestore.ErrTransactionRecoveryRequired
	store.mu.Unlock()
	runtime, _ = NewRuntime(policy, source)
	got, err = runtime.Evaluate(context.Background(), request)
	if got.Outcome != authorization.Deny || !errors.Is(err, privatestore.ErrTransactionRecoveryRequired) {
		t.Fatalf("pending policy recovery: %+v %v", got, err)
	}
}

type scriptedEvidenceSource func(context.Context, PolicyVersion, func(LiveEvidence) error) error

func (f scriptedEvidenceSource) WithSnapshot(ctx context.Context, version PolicyVersion, callback func(LiveEvidence) error) error {
	return f(ctx, version, callback)
}

type postCallbackFailingStore struct {
	*memoryPolicyStore
	errAfterView error
}

func (s *postCallbackFailingStore) View(ctx context.Context, name string, maxBytes int64, callback func([]byte, bool) error) error {
	return s.memoryPolicyStore.View(ctx, name, maxBytes, func(raw []byte, exists bool) error {
		if err := callback(raw, exists); err != nil {
			return err
		}
		return s.errAfterView
	})
}

func TestRuntimeDeniesIfPolicyStoreFailsAfterDecision(t *testing.T) {
	original, source, request := runtimeFixture(t)
	failure := errors.New("store guard changed after callback")
	store := &postCallbackFailingStore{memoryPolicyStore: original.store.(*memoryPolicyStore), errAfterView: failure}
	policy, err := NewPersisted(store)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(policy, source)
	if err != nil {
		t.Fatal(err)
	}
	got, err := runtime.Evaluate(context.Background(), request)
	if got.Outcome != authorization.Deny || !errors.Is(err, failure) || !errors.Is(err, authorization.ErrUnavailable) {
		t.Fatalf("post-decision store failure: %+v %v", got, err)
	}
}

func TestRuntimeRejectsMalformedEvidenceSources(t *testing.T) {
	for _, mode := range []string{"no callback", "duplicate callback", "error after callback", "swallowed callback error"} {
		t.Run(mode, func(t *testing.T) {
			policy, source, request := runtimeFixture(t)
			failure := errors.New("source failed after callback")
			script := scriptedEvidenceSource(func(_ context.Context, _ PolicyVersion, callback func(LiveEvidence) error) error {
				switch mode {
				case "no callback":
					return nil
				case "duplicate callback":
					_ = callback(source.current)
					_ = callback(source.current)
					return nil
				case "error after callback":
					_ = callback(source.current)
					return failure
				default:
					bad := source.current
					bad.PolicyRevision++
					_ = callback(bad)
					return nil
				}
			})
			runtime, err := NewRuntime(policy, script)
			if err != nil {
				t.Fatal(err)
			}
			got, err := runtime.Evaluate(context.Background(), request)
			if got.Outcome != authorization.Deny || err == nil {
				t.Fatalf("malformed source granted access: %+v %v", got, err)
			}
			if mode == "error after callback" && !errors.Is(err, failure) {
				t.Fatalf("source failure lost: %v", err)
			}
			if mode == "swallowed callback error" && !errors.Is(err, authorization.ErrStaleRevision) {
				t.Fatalf("callback failure lost: %v", err)
			}
		})
	}
}

func TestRuntimeApprovalBindsServiceInstance(t *testing.T) {
	policy, source, request := runtimeFixture(t)
	snapshot, err := policy.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Revision = 2
	snapshot.Operations[0].ApprovalRequired = true
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Replace(version, snapshot); err != nil {
		t.Fatal(err)
	}
	source.current.PolicyRevision = 2
	source.current.Generation = 2
	runtime, _ := NewRuntime(policy, source)
	got, err := runtime.Evaluate(context.Background(), request)
	if err != nil || got.Outcome != authorization.ApprovalRequired {
		t.Fatalf("approval request: %+v %v", got, err)
	}
	request.ApprovalID, request.ExpectedRevision = "approval", "2"
	approval := Approval{ID: "approval", InstanceID: testPolicyInstance, PolicyEpoch: request.PolicyEpoch, Principal: request.Principal, Execution: request.Execution, Target: request.Target, Operation: request.Operation, ArgumentsDigest: request.ArgumentsDigest, Revision: 2, ExpiresAt: time.Now().Add(time.Minute), Approved: true}
	source.current.Generation++
	source.current.Approvals = []Approval{approval}
	got, err = runtime.Evaluate(context.Background(), request)
	if err != nil || got.Outcome != authorization.Allow {
		t.Fatalf("matching approval: %+v %v", got, err)
	}
	source.current.Generation++
	source.current.Approvals[0].InstanceID = "different"
	got, err = runtime.Evaluate(context.Background(), request)
	if err != nil || got.Outcome != authorization.Deny {
		t.Fatalf("foreign approval: %+v %v", got, err)
	}
	source.current.Generation++
	source.current.Approvals[0].InstanceID = testPolicyInstance
	source.current.Approvals[0].PolicyEpoch = "different"
	got, err = runtime.Evaluate(context.Background(), request)
	if err != nil || got.Outcome != authorization.Deny {
		t.Fatalf("foreign epoch approval: %+v %v", got, err)
	}
}

func TestRuntimeRechecksProviderCapability(t *testing.T) {
	policy, source, request := runtimeFixture(t)
	snapshot, err := policy.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Revision = 2
	snapshot.Operations[0].Provider = ProviderRequired
	snapshot.Operations[0].ProviderAction = "read_metadata"
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Replace(version, snapshot); err != nil {
		t.Fatal(err)
	}
	source.current.PolicyRevision = 2
	source.current.Generation = 2
	source.current.ProviderCapabilities = []ProviderCapability{{Principal: request.Principal, Identity: snapshot.Attachments[0].Identity, Action: "read_metadata", Verified: true, Active: true}}
	runtime, _ := NewRuntime(policy, source)
	got, err := runtime.Evaluate(context.Background(), request)
	if err != nil || got.Outcome != authorization.Allow {
		t.Fatalf("current capability: %+v %v", got, err)
	}
	source.current.Generation++
	source.current.ProviderCapabilities[0].Active = false
	got, err = runtime.Evaluate(context.Background(), request)
	if err != nil || got.Outcome != authorization.Deny {
		t.Fatalf("revoked capability: %+v %v", got, err)
	}
}
