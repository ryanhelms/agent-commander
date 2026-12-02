package workspacepolicy

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentcommander/internal/authorization"
)

func executionFixture() (Snapshot, authorization.Request, authorization.Operation, authorization.Operation) {
	input, request, write, _ := fixture()
	read := request.Operation
	plan := authorization.Operation{ID: "project.plan", Version: 1, Action: "plan"}
	status := authorization.Operation{ID: "run.status", Version: 1, Action: "read"}
	input.Operations[0].RequiresActiveExecution = true
	input.Operations[1].RequiresActiveExecution = true
	input.Operations = append(input.Operations,
		Operation{Identity: plan, Target: Project, Provider: NoProvider, RequiresActiveExecution: true},
		Operation{Identity: status, Target: Project, Provider: NoProvider, HistoryMetadataOnly: true})
	input.Workspaces[0].Grants[0].Operations = append(input.Workspaces[0].Grants[0].Operations, plan, status)
	input.Attachments = append(input.Attachments, RepositoryAttachment{ID: "a0", ProjectID: "p1"})
	runScope := ExecutionScope{Operations: []authorization.Operation{plan}, Attachments: []AttachmentPermission{
		{AttachmentID: "a0", Operations: []authorization.Operation{read, write, plan}},
		{AttachmentID: "a1", Operations: []authorization.Operation{read, write, plan}},
	}}
	workerScope := ExecutionScope{Operations: []authorization.Operation{plan}, Attachments: []AttachmentPermission{
		{AttachmentID: "a1", Operations: []authorization.Operation{read, plan}},
	}}
	input.Runs = []Run{{ID: "run", WorkspaceID: "ws", ProjectID: "p1", Principal: request.Principal,
		HostID: "mac", CoordinatorID: "coordinator", Active: true, Scope: runScope}}
	input.Hosts = []Host{{ID: "mac", Verified: true, Available: true}, {ID: "linux", Verified: true, Available: true}}
	input.Workers = []Worker{
		{ID: "coordinator", RunID: "run", HostID: "mac", Active: true, Scope: runScope},
		{ID: "child", RunID: "run", ParentID: "coordinator", HostID: "linux", Active: true, Scope: workerScope},
	}
	request.Execution = authorization.Execution{Actor: authorization.Principal{Kind: "worker", ID: "child"}, RunID: "run", WorkerID: "child", HostID: "linux"}
	return input, request, plan, status
}

func TestActiveExecutionChecksRunWorkerAndAttachmentScopes(t *testing.T) {
	input, req, plan, _ := executionFixture()
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Allow)
	cases := []struct {
		name   string
		change func(*authorization.Request)
	}{
		{"wrong worker host", func(r *authorization.Request) { r.Execution.HostID = "mac" }},
		{"unknown run", func(r *authorization.Request) { r.Execution.RunID = "missing" }},
		{"unknown worker", func(r *authorization.Request) { r.Execution.WorkerID = "missing"; r.Execution.Actor.ID = "missing" }},
		{"different principal", func(r *authorization.Request) { r.Principal.ID = "other" }},
		{"other project attachment", func(r *authorization.Request) { r.Target.AttachmentID = "a2" }},
		{"outside child scope", func(r *authorization.Request) { r.Target.AttachmentID = "a0" }},
		{"explicitly empty selection", func(r *authorization.Request) { r.Execution.RequestedScope = []string{} }},
		{"requested outside worker", func(r *authorization.Request) { r.Execution.RequestedScope = []string{"a0", "a1"} }},
		{"duplicate request", func(r *authorization.Request) { r.Execution.RequestedScope = []string{"a1", "a1"} }},
		{"unsorted request", func(r *authorization.Request) { r.Execution.RequestedScope = []string{"a1", "a0"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { r := req; tc.change(&r); decision(t, e, r, authorization.Deny) })
	}
	project := req
	project.Operation = plan
	project.Target.AttachmentID = ""
	decision(t, e, project, authorization.Allow)
	project.Execution.RequestedScope = []string{}
	decision(t, e, project, authorization.Allow)
	project.Execution.RequestedScope = []string{"a0"}
	decision(t, e, project, authorization.Deny)
	input.Revision++
	input.Workers[0].Active = false
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Deny)
}

func TestVerifiedActorMustMatchExecution(t *testing.T) {
	input, req, _, _ := executionFixture()
	second := input.Runs[0]
	second.ID, second.CoordinatorID = "other-run", "other-coordinator"
	input.Runs = append(input.Runs, second)
	coordinator := input.Workers[0]
	coordinator.ID, coordinator.RunID = second.CoordinatorID, second.ID
	input.Workers = append(input.Workers, coordinator)
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	owner := req
	owner.Target.AttachmentID = "a0"
	owner.Execution = authorization.Execution{Actor: req.Principal, RunID: "run", HostID: "mac"}
	decision(t, e, owner, authorization.Allow)
	missing := req
	missing.Execution.WorkerID = ""
	missing.Target.AttachmentID = "a0"
	if got, err := e.evaluateRequest(context.Background(), missing); got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrInvalidRequest) {
		t.Fatalf("missing worker ID: %+v, %v", got, err)
	}
	spoofed := req
	spoofed.Execution.Actor.ID = "other-coordinator"
	if got, err := e.evaluateRequest(context.Background(), spoofed); got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrInvalidRequest) {
		t.Fatalf("inconsistent actor: %+v, %v", got, err)
	}
	crossRun := req
	crossRun.Execution.RunID = "other-run"
	decision(t, e, crossRun, authorization.Deny)
	missingActor := req
	missingActor.Execution.Actor = authorization.Principal{}
	if got, err := e.evaluateRequest(context.Background(), missingActor); got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrInvalidRequest) {
		t.Fatalf("missing actor: %+v, %v", got, err)
	}
}

func TestHistoricMetadataAllowsAuthorizedObserverWithoutWorkScope(t *testing.T) {
	input, req, _, status := executionFixture()
	bob := authorization.Principal{Kind: "user", ID: "bob"}
	input.Principals = append(input.Principals, Principal{Identity: bob, Verified: true, Active: true})
	input.Workspaces[0].Grants = append(input.Workspaces[0].Grants, Grant{Principal: bob, Operations: []authorization.Operation{status}})
	input.Runs[0].Active = false
	input.Runs[0].HostID = ""
	input.Hosts = nil
	input.Workers[0].Active = false
	input.Workers[1].Active = false
	input.Workers[0].HostID = ""
	input.Workers[1].HostID = ""
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	req.Principal, req.Operation, req.Target.AttachmentID = bob, status, ""
	req.Execution = authorization.Execution{Actor: bob, RunID: "run"}
	decision(t, e, req, authorization.Allow)
	req.Execution.RequestedScope = []string{"a1"}
	decision(t, e, req, authorization.Deny)
	req.Execution.RequestedScope = nil
	req.Target.AttachmentID = "a1"
	decision(t, e, req, authorization.Deny)
}

func TestActiveExecutionRequiresTrustedAvailablePlacement(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Snapshot, *authorization.Request)
	}{
		{"missing run host", func(s *Snapshot, r *authorization.Request) { s.Runs[0].HostID = "" }},
		{"run-only missing host", func(s *Snapshot, r *authorization.Request) {
			s.Runs[0].HostID = ""
			r.Execution = authorization.Execution{Actor: r.Principal, RunID: "run"}
		}},
		{"missing coordinator host", func(s *Snapshot, r *authorization.Request) { s.Workers[0].HostID = "" }},
		{"missing worker host", func(s *Snapshot, r *authorization.Request) { s.Workers[1].HostID = ""; r.Execution.HostID = "" }},
		{"unknown worker host", func(s *Snapshot, r *authorization.Request) {
			s.Workers[1].HostID = "unknown"
			r.Execution.HostID = "unknown"
		}},
		{"unverified worker host", func(s *Snapshot, r *authorization.Request) { s.Hosts[1].Verified = false }},
		{"offline worker host", func(s *Snapshot, r *authorization.Request) { s.Hosts[1].Available = false }},
		{"offline coordinator host", func(s *Snapshot, r *authorization.Request) { s.Hosts[0].Available = false }},
		{"run coordinator mismatch", func(s *Snapshot, r *authorization.Request) { s.Runs[0].HostID = "linux" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input, req, _, _ := executionFixture()
			tc.change(&input, &req)
			e, err := newEvaluator(input)
			if err != nil {
				t.Fatal(err)
			}
			decision(t, e, req, authorization.Deny)
		})
	}
}

func TestRunOnlyExecutionIsLimitedToCoordinatorScope(t *testing.T) {
	input, req, plan, _ := executionFixture()
	// The run includes a0 and a1. Its coordinator and child can only use a1.
	input.Workers[0].Scope.Attachments = input.Workers[0].Scope.Attachments[1:]
	input.Attachments[2].Overrides = []AttachmentOverride{{Principal: req.Principal, Mode: Restrict, Operations: []authorization.Operation{req.Operation}}}
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	req.Execution = authorization.Execution{Actor: req.Principal, RunID: "run"}
	req.Target.AttachmentID = "a0"
	decision(t, e, req, authorization.Deny)
	req.Target.AttachmentID = "a1"
	decision(t, e, req, authorization.Allow)
	// An omitted selection applies the same coordinator scope when checking
	// per-attachment restrictions on a project operation.
	req.Operation, req.Target.AttachmentID = plan, ""
	decision(t, e, req, authorization.Allow)
	req.Execution.RequestedScope = []string{"a0"}
	decision(t, e, req, authorization.Deny)
}

func TestExecutionSnapshotRejectsWideningCyclesAndUnresolvedSelection(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Snapshot)
	}{
		{"wider worker", func(s *Snapshot) {
			s.Workers[1].Scope = s.Runs[0].Scope
			s.Workers[0].Scope.Attachments = s.Workers[0].Scope.Attachments[1:]
		}},
		{"cycle", func(s *Snapshot) { s.Workers[0].ParentID = "child" }},
		{"unknown parent", func(s *Snapshot) { s.Workers[1].ParentID = "missing" }},
		{"cross project", func(s *Snapshot) { s.Runs[0].Scope.Attachments[0].AttachmentID = "a2" }},
		{"unresolved selection", func(s *Snapshot) { s.Runs[0].Scope.Attachments = nil }},
		{"missing coordinator", func(s *Snapshot) { s.Runs[0].CoordinatorID = "missing"; s.Workers = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input, _, _, _ := executionFixture()
			tc.change(&input)
			if _, err := newEvaluator(input); err == nil {
				t.Fatal("accepted invalid execution snapshot")
			}
		})
	}
}

func TestExecutionScopesDefensiveCopiesAndRevocation(t *testing.T) {
	input, req, _, _ := executionFixture()
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	input.Workers[1].Scope.Attachments[0].AttachmentID = "a2"
	input.Runs[0].Scope.Attachments[1].Operations[0].ID = "changed"
	input.Hosts[1].Verified = false
	decision(t, e, req, authorization.Allow)
	input, _, _, _ = executionFixture()
	input.Revision = 2
	input.Workers[1].Active = false
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Deny)
}

func TestApprovalBindsExecutionScopeAndPresence(t *testing.T) {
	input, req, plan, _ := executionFixture()
	input.Operations[3].ApprovalRequired = true
	req.Operation, req.Target.AttachmentID = plan, ""
	req.ApprovalID, req.ExpectedRevision = "approval", "1"
	approvedExecution := req.Execution
	approvedExecution.RequestedScope = []string{}
	input.Approvals = []Approval{{ID: req.ApprovalID, InstanceID: req.InstanceID, PolicyEpoch: req.PolicyEpoch, Principal: req.Principal, Target: req.Target,
		Operation: req.Operation, Execution: approvedExecution, ArgumentsDigest: req.ArgumentsDigest,
		Revision: 1, ExpiresAt: time.Now().Add(time.Hour), Approved: true}}
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Deny) // omitted is distinct from explicit empty
	req.Execution.RequestedScope = []string{}
	decision(t, e, req, authorization.Allow)
	otherApproval := input
	otherApproval.Approvals = append([]Approval(nil), input.Approvals...)
	otherApproval.Approvals[0].Execution.Actor.ID = "other-worker"
	otherEvaluator, err := newEvaluator(otherApproval)
	if err != nil {
		t.Fatal(err)
	}
	decision(t, otherEvaluator, req, authorization.Deny)
	wrongActor := req
	wrongActor.Execution.Actor = req.Principal
	wrongActor.Execution.WorkerID = ""
	wrongActor.Execution.HostID = "mac"
	decision(t, e, wrongActor, authorization.Deny)
	req.Execution.RequestedScope = []string{"a1"}
	decision(t, e, req, authorization.Deny)
	input.Approvals[0].Execution.RequestedScope = []string{"a1", "a0"}
	input.Revision = 2
	if err := e.replace(input); err == nil {
		t.Fatal("accepted noncanonical approval scope")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := e.evaluateRequest(ctx, req); got.Outcome != authorization.Deny || err == nil {
		t.Fatal("canceled request was accepted")
	}
}

func TestApprovalExecutionScopeIsDefensivelyCopied(t *testing.T) {
	input, req, plan, _ := executionFixture()
	input.Operations[3].ApprovalRequired = true
	req.Operation, req.Target.AttachmentID = plan, ""
	req.ApprovalID, req.ExpectedRevision = "approval", "1"
	approvedExecution := req.Execution
	approvedExecution.RequestedScope = []string{"a1"}
	input.Approvals = []Approval{{ID: req.ApprovalID, InstanceID: req.InstanceID, PolicyEpoch: req.PolicyEpoch, Principal: req.Principal, Target: req.Target,
		Operation: req.Operation, Execution: approvedExecution, ArgumentsDigest: req.ArgumentsDigest,
		Revision: 1, ExpiresAt: time.Now().Add(time.Hour), Approved: true}}
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	input.Approvals[0].Execution.RequestedScope[0] = "a0"
	req.Execution.RequestedScope = []string{"a1"}
	decision(t, e, req, authorization.Allow)
	if err := e.replace(input); err == nil {
		t.Fatal("accepted a replacement with a reused revision")
	}
}
