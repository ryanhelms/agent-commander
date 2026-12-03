package workspacepolicy

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/authorization"
)

func fixture() (Snapshot, authorization.Request, authorization.Operation, authorization.Operation) {
	principal := authorization.Principal{Kind: "user", ID: "alice"}
	read := authorization.Operation{ID: "repository.read", Version: 1, Action: "read"}
	write := authorization.Operation{ID: "repository.write", Version: 1, Action: "write"}
	share := authorization.Operation{ID: "result.share", Version: 1, Action: "share"}
	req := authorization.Request{InstanceID: "0123456789abcdef0123456789abcdef", PolicyEpoch: "fedcba9876543210fedcba9876543210", Principal: principal, Target: authorization.Target{WorkspaceID: "ws", ProjectID: "p1", AttachmentID: "a1"}, Operation: read,
		Execution: authorization.Execution{Actor: principal}, ArgumentsDigest: authorization.ArgumentDigest{Version: 1, Algorithm: "sha256", Value: "digest"}}
	input := Snapshot{InstanceID: req.InstanceID, PolicyEpoch: req.PolicyEpoch, Revision: 1, Principals: []Principal{{Identity: principal, Verified: true, Active: true}},
		Workspaces:  []WorkspacePolicy{{ID: "ws", Grants: []Grant{{Principal: principal, Operations: []authorization.Operation{read, write}}}}},
		Projects:    []ProjectPolicy{{ID: "p1", WorkspaceID: "ws", Members: []ProjectMember{{Principal: principal, Mode: Inherit}}}, {ID: "p2", WorkspaceID: "ws", Members: []ProjectMember{{Principal: principal, Mode: Inherit}}}},
		Attachments: []RepositoryAttachment{{ID: "a1", ProjectID: "p1"}, {ID: "a2", ProjectID: "p2"}},
		Operations:  []Operation{{Identity: read, Target: Attachment, Provider: NoProvider}, {Identity: write, Target: Attachment, ApprovalRequired: true, Provider: NoProvider}, {Identity: share, Target: Attachment, Provider: NoProvider, ResultSharing: true}}}
	return input, req, write, share
}

func decision(t *testing.T, e *evaluator, req authorization.Request, want authorization.Outcome) {
	t.Helper()
	got, err := e.evaluateRequest(context.Background(), req)
	if err != nil || got.Outcome != want {
		t.Fatalf("got %+v, %v; want %s", got, err, want)
	}
}

func TestProjectInheritanceAndNarrowing(t *testing.T) {
	input, req, write, share := fixture()
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Allow)
	req.Operation = share
	decision(t, e, req, authorization.Deny)
	input.Revision++
	input.Projects[0].Members[0].Mode = Restrict
	input.Projects[0].Members[0].Operations = []authorization.Operation{write, share}
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	req.Operation = share
	decision(t, e, req, authorization.Deny) // Project cannot widen the workspace ceiling.
	req.Operation = authorization.Operation{ID: "repository.read", Version: 1, Action: "read"}
	decision(t, e, req, authorization.Deny)
	req.Operation = write
	decision(t, e, req, authorization.ApprovalRequired)
	input.Revision++
	input.Projects[0].Members = nil
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.ApprovalRequired)
}

func TestDirectEvaluatorRejectsForeignInstanceAndEpoch(t *testing.T) {
	input, request, _, _ := fixture()
	evaluator, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*authorization.Request){
		func(r *authorization.Request) { r.InstanceID = "fedcba9876543210fedcba9876543210" },
		func(r *authorization.Request) { r.PolicyEpoch = "0123456789abcdef0123456789abcdef" },
	} {
		other := request
		change(&other)
		got, err := evaluator.evaluateRequest(context.Background(), other)
		if got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrInvalidRequest) {
			t.Fatalf("foreign policy binding: %+v %v", got, err)
		}
	}
	input.PolicyEpoch = ""
	if _, err := newEvaluator(input); err == nil {
		t.Fatal("accepted unbound policy")
	}
}

func TestAttachmentAndUnsupportedScopeFailClosed(t *testing.T) {
	input, req, _, _ := fixture()
	provider := authorization.Operation{ID: "repository.provider", Version: 1, Action: "read"}
	input.Operations = append(input.Operations, Operation{Identity: provider, Target: Attachment, Provider: ProviderRequired, ProviderAction: "read_metadata"})
	input.Workspaces[0].Grants[0].Operations = append(input.Workspaces[0].Grants[0].Operations, provider)
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		change func(*authorization.Request)
	}{
		{"wrong project attachment", func(r *authorization.Request) { r.Target.AttachmentID = "a2" }},
		{"unknown attachment", func(r *authorization.Request) { r.Target.AttachmentID = "missing" }},
		{"wrong workspace", func(r *authorization.Request) { r.Target.WorkspaceID = "missing" }},
		{"unknown operation", func(r *authorization.Request) { r.Operation.Version++ }},
		{"provider", func(r *authorization.Request) { r.Operation = provider }},
		{"host", func(r *authorization.Request) { r.Execution.HostID = "host" }},
		{"run", func(r *authorization.Request) { r.Execution.RunID = "run" }},
		{"worker", func(r *authorization.Request) {
			r.Execution.RunID = "run"
			r.Execution.WorkerID = "worker"
			r.Execution.Actor = authorization.Principal{Kind: "worker", ID: "worker"}
		}},
		{"requested scope", func(r *authorization.Request) { r.Execution.RequestedScope = []string{"a1"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { r := req; tc.change(&r); decision(t, e, r, authorization.Deny) })
	}
}

func TestApprovalMustMatchCurrentExactRequest(t *testing.T) {
	input, req, write, _ := fixture()
	req.Operation = write
	input.Approvals = []Approval{{ID: "approved", InstanceID: req.InstanceID, PolicyEpoch: req.PolicyEpoch, Principal: req.Principal, Target: req.Target, Operation: req.Operation,
		Execution: req.Execution, ArgumentsDigest: req.ArgumentsDigest, Revision: 1, ExpiresAt: time.Now().Add(time.Hour), Approved: true}}
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.ApprovalRequired)
	req.ApprovalID, req.ExpectedRevision = "approved", "1"
	decision(t, e, req, authorization.Allow)
	wrongDigest := req
	wrongDigest.ArgumentsDigest.Value = "different"
	decision(t, e, wrongDigest, authorization.Deny)
	wrongTarget := req
	wrongTarget.Target.ProjectID, wrongTarget.Target.AttachmentID = "p2", "a2"
	decision(t, e, wrongTarget, authorization.Deny)
	input.Revision = 2
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	if got, err := e.evaluateRequest(context.Background(), req); got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrStaleRevision) {
		t.Fatalf("stale request %+v, %v", got, err)
	}
	req.ExpectedRevision = "2"
	decision(t, e, req, authorization.Deny)
	input.Revision = 3
	input.Approvals[0].Revision = 3
	input.Approvals[0].ExpiresAt = time.Now().Add(-time.Second)
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	req.ExpectedRevision = "3"
	decision(t, e, req, authorization.Deny)
}

func TestApprovalRequirementIsInheritedAndCanBeNarrowed(t *testing.T) {
	input, req, _, _ := fixture()
	input.Workspaces[0].Grants[0].ApprovalRequired = true
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.ApprovalRequired)
	input.Revision++
	input.Workspaces[0].Grants[0].ApprovalRequired = false
	input.Projects[0].Members[0].ApprovalRequired = true
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.ApprovalRequired)
}

func TestResultSharingAndRecipientRequestsFailClosed(t *testing.T) {
	input, req, _, share := fixture()
	input.Workspaces[0].Grants[0].Operations = append(input.Workspaces[0].Grants[0].Operations, share)
	input.Operations[2].ApprovalRequired = true
	input.Approvals = []Approval{{ID: "approved", InstanceID: req.InstanceID, PolicyEpoch: req.PolicyEpoch, Principal: req.Principal, Target: req.Target, Operation: share,
		ArgumentsDigest: req.ArgumentsDigest, Revision: 1, ExpiresAt: time.Now().Add(time.Hour), Approved: true}}
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	// A result-sharing action is denied even when the initiator has permission
	// and exact, current approval, because recipient policy is unavailable.
	req.Operation = share
	decision(t, e, req, authorization.Deny)
	req.ApprovalID, req.ExpectedRevision = "approved", "1"
	decision(t, e, req, authorization.Deny)
	for _, recipient := range []authorization.Principal{
		{Kind: "user", ID: "alice"},
		{Kind: "user", ID: "unauthorized"},
	} {
		req.Recipient = recipient
		decision(t, e, req, authorization.Deny)
		// Recipient-bearing requests for any other action also fail closed.
		other := req
		other.Operation = input.Operations[0].Identity
		other.ApprovalID, other.ExpectedRevision = "", ""
		decision(t, e, other, authorization.Deny)
	}
	req.Recipient = authorization.Principal{Kind: "user"}
	if got, err := e.evaluateRequest(context.Background(), req); got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrInvalidRequest) {
		t.Fatalf("malformed recipient: %+v, %v", got, err)
	}
}

func TestApprovalBindsRecipient(t *testing.T) {
	input, req, write, _ := fixture()
	req.Operation, req.ApprovalID, req.ExpectedRevision = write, "approval", "1"
	input.Approvals = []Approval{{ID: req.ApprovalID, InstanceID: req.InstanceID, PolicyEpoch: req.PolicyEpoch, Principal: req.Principal, Recipient: authorization.Principal{Kind: "user", ID: "bob"},
		Target: req.Target, Operation: req.Operation, ArgumentsDigest: req.ArgumentsDigest, Revision: 1, ExpiresAt: time.Now().Add(time.Hour), Approved: true}}
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Deny)
}

func TestSnapshotCopiesRevocationAndCancellation(t *testing.T) {
	input, req, _, _ := fixture()
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	input.Principals[0].Active = false
	input.Workspaces[0].Grants[0].Operations[0].ID = "modified"
	input.Projects[0].Members[0].Mode = Restrict
	input.Attachments[0].ProjectID = "p2"
	input.Operations[0].Provider = ProviderRequired
	decision(t, e, req, authorization.Allow)
	input, _, _, _ = fixture()
	input.Revision = 2
	input.Principals[0].Active = false
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Deny)
	if err := e.replace(input); !errors.Is(err, authorization.ErrStaleRevision) {
		t.Fatalf("reused revision: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := e.evaluateRequest(ctx, req); got.Outcome != authorization.Deny || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request %+v, %v", got, err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_, _ = e.evaluateRequest(context.Background(), req)
			}
		}()
	}
	input.Revision = 3
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
}

func TestInvalidSnapshotRejected(t *testing.T) {
	input, _, _, _ := fixture()
	input.Projects[0].Members[0].Mode = "unknown"
	if _, err := newEvaluator(input); err == nil {
		t.Fatal("accepted unknown project policy")
	}
	input, _, _, _ = fixture()
	input.Operations = append(input.Operations, input.Operations[0])
	if _, err := newEvaluator(input); err == nil {
		t.Fatal("accepted duplicate operation version")
	}
	input, _, _, _ = fixture()
	input.Operations[0].Provider = ""
	if _, err := newEvaluator(input); err == nil {
		t.Fatal("accepted an unspecified provider requirement")
	}
}

func TestUnverifiedPrincipalAndInvalidReplacementDenySafely(t *testing.T) {
	input, req, _, _ := fixture()
	input.Principals[0].Verified = false
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Deny)
	input.Revision++
	input.Principals[0].Verified = true
	input.Operations[0].Provider = ""
	if err := e.replace(input); err == nil {
		t.Fatal("accepted invalid replacement")
	}
	decision(t, e, req, authorization.Deny)
}

// pauseAfterDecision blocks authorization.Evaluate's second cancellation
// check, after its delegate has computed the decision.
type pauseAfterDecision struct {
	context.Context
	checks  atomic.Int32
	entered chan struct{}
	resume  chan struct{}
}

func (p *pauseAfterDecision) Err() error {
	if p.checks.Add(1) == 2 {
		close(p.entered)
		<-p.resume
	}
	return p.Context.Err()
}

func TestSnapshotReplacementBeforeReturnDeniesOldDecision(t *testing.T) {
	for _, expected := range []string{"", "1"} {
		t.Run("expected="+expected, func(t *testing.T) {
			input, request, _, _ := fixture()
			request.ExpectedRevision = expected
			e, err := newEvaluator(input)
			if err != nil {
				t.Fatal(err)
			}
			ctx := &pauseAfterDecision{Context: context.Background(), entered: make(chan struct{}), resume: make(chan struct{})}
			type result struct {
				decision authorization.Decision
				err      error
			}
			done := make(chan result, 1)
			go func() { d, err := e.evaluateRequest(ctx, request); done <- result{d, err} }()
			<-ctx.entered
			input.Revision = 2
			input.Principals[0].Active = false
			err = e.replace(input)
			close(ctx.resume)
			if err != nil {
				t.Fatal(err)
			}
			got := <-done
			if got.decision.Outcome != authorization.Deny || !errors.Is(got.err, authorization.ErrStaleRevision) {
				t.Fatalf("returned old decision %+v, %v", got.decision, got.err)
			}
		})
	}
}
