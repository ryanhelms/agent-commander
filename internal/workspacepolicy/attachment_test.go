package workspacepolicy

import (
	"context"
	"errors"
	"testing"

	"agentcommander/internal/authorization"
)

func TestAttachmentRestrictionsAndProjectIsolation(t *testing.T) {
	input, req, write, _ := fixture()
	read := req.Operation
	input.Operations[1].ApprovalRequired = false
	// a1 and a2 can represent the same underlying repository in two projects.
	// Its identity does not determine either attachment's policy.
	input.Attachments = append(input.Attachments, RepositoryAttachment{ID: "a0", ProjectID: "p1", Overrides: []AttachmentOverride{
		{Principal: req.Principal, Mode: Restrict, Operations: []authorization.Operation{read}},
	}})
	input.Attachments[1].Overrides = []AttachmentOverride{{Principal: req.Principal, Mode: Restrict, Operations: []authorization.Operation{read}}}
	bob := authorization.Principal{Kind: "user", ID: "bob"}
	input.Principals = append(input.Principals, Principal{Identity: bob, Verified: true, Active: true})
	input.Workspaces[0].Grants = append(input.Workspaces[0].Grants, Grant{Principal: bob, Operations: []authorization.Operation{read, write}})
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a0", "a1"} {
		r := req
		r.Target.AttachmentID = id
		decision(t, e, r, authorization.Allow)
	}
	req.Operation = write
	req.Target.AttachmentID = "a0"
	decision(t, e, req, authorization.Deny)
	other := req
	other.Principal = bob
	other.Execution.Actor = bob
	decision(t, e, other, authorization.Allow)
	req.Target.AttachmentID = "a1"
	decision(t, e, req, authorization.Allow)
	// a2's distinct project and restriction must not inherit a1's write grant.
	req.Target.ProjectID, req.Target.AttachmentID = "p2", "a2"
	decision(t, e, req, authorization.Deny)
	req.Target.ProjectID = "p1"
	decision(t, e, req, authorization.Deny)
	input.Revision = 2
	input.Attachments[0].Overrides = []AttachmentOverride{{Principal: req.Principal, Mode: Restrict, Operations: []authorization.Operation{read}}}
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	req.Target.ProjectID, req.Target.AttachmentID = "p1", "a1"
	req.ExpectedRevision = "1"
	if got, err := e.evaluateRequest(context.Background(), req); got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrStaleRevision) {
		t.Fatalf("stale policy returned %+v, %v", got, err)
	}
	req.ExpectedRevision = ""
	decision(t, e, req, authorization.Deny)
	req.Operation = read
	decision(t, e, req, authorization.Allow)
}

func TestAttachmentApprovalAndDefensiveCopy(t *testing.T) {
	input, req, _, _ := fixture()
	input.Attachments[0].Overrides = []AttachmentOverride{{Principal: req.Principal, Mode: Inherit, ApprovalRequired: true}}
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	input.Attachments[0].Overrides[0].ApprovalRequired = false
	decision(t, e, req, authorization.ApprovalRequired)
	input.Revision = 2
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Allow)
}

func TestAttachmentRestrictionOperationsAreDefensivelyCopied(t *testing.T) {
	input, req, write, _ := fixture()
	input.Operations[1].ApprovalRequired = false
	input.Attachments[0].Overrides = []AttachmentOverride{{Principal: req.Principal, Mode: Restrict, Operations: []authorization.Operation{req.Operation}}}
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	input.Attachments[0].Overrides[0].Operations[0] = write
	decision(t, e, req, authorization.Allow)
	req.Operation = write
	decision(t, e, req, authorization.Deny)
}

func TestProjectExecutionChecksEverySelectedAttachmentRestriction(t *testing.T) {
	input, req, plan, _ := executionFixture()
	input.Attachments[2].Overrides = []AttachmentOverride{{Principal: req.Principal, Mode: Restrict, Operations: []authorization.Operation{req.Operation}}}
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	req.Operation, req.Target.AttachmentID = plan, ""
	req.Execution.WorkerID, req.Execution.HostID = "coordinator", "mac"
	req.Execution.Actor.ID = "coordinator"
	decision(t, e, req, authorization.Deny) // omitted selects a0 and a1
	req.Execution.RequestedScope = []string{"a1"}
	decision(t, e, req, authorization.Allow)
	req.Execution.RequestedScope = []string{}
	decision(t, e, req, authorization.Allow)
	input.Revision = 2
	input.Attachments[0].Overrides = []AttachmentOverride{{Principal: req.Principal, Mode: Inherit, ApprovalRequired: true}}
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	req.Execution.RequestedScope = []string{"a1"}
	decision(t, e, req, authorization.ApprovalRequired)
}

func TestInvalidAttachmentOverridesRejected(t *testing.T) {
	input, req, _, _ := fixture()
	input.Attachments[0].Overrides = []AttachmentOverride{{Principal: req.Principal, Mode: "unknown"}}
	if _, err := newEvaluator(input); err == nil {
		t.Fatal("accepted unknown override")
	}
	input.Attachments[0].Overrides = []AttachmentOverride{{Principal: req.Principal, Mode: Inherit}, {Principal: req.Principal, Mode: Restrict}}
	if _, err := newEvaluator(input); err == nil {
		t.Fatal("accepted duplicate override")
	}
}
