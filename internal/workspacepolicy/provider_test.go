package workspacepolicy

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentcommander/internal/authorization"
)

func providerIdentity(instance, repository string) RepositoryIdentity {
	return RepositoryIdentity{ContractVersion: 1, ProviderID: "example.scm", InstanceID: instance, RepositoryID: repository}
}

func TestProviderEvidenceRespectsProjectAndProviderInstance(t *testing.T) {
	input, req, write, _ := fixture()
	read := req.Operation
	input.Operations[0].Provider, input.Operations[0].ProviderAction = ProviderRequired, "read_metadata"
	input.Operations[1].Provider, input.Operations[1].ProviderAction, input.Operations[1].ApprovalRequired = ProviderRequired, "push", false
	identity := providerIdentity("cloud", "42")
	otherInstance := providerIdentity("enterprise", "42")
	input.Attachments[0].Identity, input.Attachments[0].IdentityVerified = identity, true
	input.Attachments[1].Identity, input.Attachments[1].IdentityVerified = identity, true
	input.Attachments[1].Overrides = []AttachmentOverride{{Principal: req.Principal, Mode: Restrict, Operations: []authorization.Operation{read}}}
	input.Attachments = append(input.Attachments, RepositoryAttachment{ID: "a0", ProjectID: "p1", Identity: otherInstance, IdentityVerified: true})
	input.ProviderCapabilities = []ProviderCapability{
		{Principal: req.Principal, Identity: identity, Action: "read_metadata", Verified: true, Active: true},
		{Principal: req.Principal, Identity: identity, Action: "push", Verified: true, Active: true},
	}
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Allow) // Zero expiry does not revoke evidence.
	req.Operation = write
	decision(t, e, req, authorization.Allow)
	req.Target.ProjectID, req.Target.AttachmentID = "p2", "a2"
	decision(t, e, req, authorization.Deny) // Same identity, separate project restriction.
	req.Operation = read
	decision(t, e, req, authorization.Allow)
	req.Target.ProjectID, req.Target.AttachmentID = "p1", "a0"
	decision(t, e, req, authorization.Deny) // Same native ID, another provider instance.
	input.Revision++
	input.ProviderCapabilities = append(input.ProviderCapabilities, ProviderCapability{Principal: req.Principal, Identity: otherInstance, Action: "read_metadata", Verified: true, Active: true})
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Allow)
	req.Operation = write
	decision(t, e, req, authorization.Deny) // Read evidence cannot authorize push.
}

func TestProviderEvidenceRevocationExpiryAndDefensiveCopy(t *testing.T) {
	input, req, _, _ := fixture()
	identity := providerIdentity("cloud", "123")
	input.Operations[0].Provider, input.Operations[0].ProviderAction = ProviderRequired, "read_metadata"
	input.Attachments[0].Identity, input.Attachments[0].IdentityVerified = identity, true
	input.ProviderCapabilities = []ProviderCapability{{Principal: req.Principal, Identity: identity, Action: "read_metadata", Verified: true, Active: true}}
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	input.Attachments[0].Identity.InstanceID = "changed"
	input.ProviderCapabilities[0].Active = false
	decision(t, e, req, authorization.Allow)
	input.Attachments[0].Identity = identity
	input.Revision = 2
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	req.ExpectedRevision = "1"
	if got, err := e.evaluateRequest(context.Background(), req); got.Outcome != authorization.Deny || !errors.Is(err, authorization.ErrStaleRevision) {
		t.Fatalf("stale evidence %+v, %v", got, err)
	}
	req.ExpectedRevision = ""
	decision(t, e, req, authorization.Deny)
	input.Revision = 3
	input.ProviderCapabilities[0].Active = true
	input.ProviderCapabilities[0].Verified = false
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Deny)
	input.Revision = 4
	input.ProviderCapabilities[0].Verified = true
	input.ProviderCapabilities[0].ExpiresAt = time.Now().Add(-time.Second)
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Deny)
	input.Revision = 5
	input.ProviderCapabilities[0].ExpiresAt = time.Time{}
	input.Attachments[0].IdentityVerified = false
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Deny)
}

func TestProviderEvidenceIsPrincipalSpecific(t *testing.T) {
	input, req, _, _ := fixture()
	identity := providerIdentity("cloud", "123")
	input.Operations[0].Provider, input.Operations[0].ProviderAction = ProviderRequired, "read_metadata"
	input.Attachments[0].Identity, input.Attachments[0].IdentityVerified = identity, true
	input.ProviderCapabilities = []ProviderCapability{{Principal: req.Principal, Identity: identity, Action: "read_metadata", Verified: true, Active: true}}
	bob := authorization.Principal{Kind: "user", ID: "bob"}
	input.Principals = append(input.Principals, Principal{Identity: bob, Verified: true, Active: true})
	input.Workspaces[0].Grants = append(input.Workspaces[0].Grants, Grant{Principal: bob, Operations: []authorization.Operation{req.Operation}})
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Allow)
	req.Principal, req.Execution.Actor = bob, bob
	decision(t, e, req, authorization.Deny)
	input.Revision++
	input.ProviderCapabilities = append(input.ProviderCapabilities, ProviderCapability{Principal: bob, Identity: identity, Action: "read_metadata", Verified: true, Active: true})
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Allow)
}

func TestProviderProjectOperationRequiresEvidenceForEverySelectedAttachment(t *testing.T) {
	input, req, plan, _ := executionFixture()
	input.Operations[3].Provider, input.Operations[3].ProviderAction = ProviderRequired, "read_metadata"
	identity0, identity1 := providerIdentity("cloud", "0"), providerIdentity("cloud", "1")
	input.Attachments[0].Identity, input.Attachments[0].IdentityVerified = identity1, true
	input.Attachments[2].Identity, input.Attachments[2].IdentityVerified = identity0, true
	input.ProviderCapabilities = []ProviderCapability{{Principal: req.Principal, Identity: identity1, Action: "read_metadata", Verified: true, Active: true}}
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	req.Operation, req.Target.AttachmentID = plan, ""
	req.Execution.Actor.ID, req.Execution.WorkerID, req.Execution.HostID = "coordinator", "coordinator", "mac"
	decision(t, e, req, authorization.Deny) // Omitted selection includes a0 and a1.
	req.Execution.RequestedScope = []string{"a1"}
	decision(t, e, req, authorization.Allow)
	req.Execution.RequestedScope = []string{}
	decision(t, e, req, authorization.Deny) // No attachment may not become an allow.
	req.Execution.RequestedScope = []string{"a0", "a1"}
	decision(t, e, req, authorization.Deny)
	input.Revision++
	input.ProviderCapabilities = append(input.ProviderCapabilities, ProviderCapability{Principal: req.Principal, Identity: identity0, Action: "read_metadata", Verified: true, Active: true})
	if err := e.replace(input); err != nil {
		t.Fatal(err)
	}
	decision(t, e, req, authorization.Allow)
}

func TestProviderProjectOperationWithoutRunHasNoProvableTarget(t *testing.T) {
	input, req, _, _ := fixture()
	op := authorization.Operation{ID: "project.provider", Version: 1, Action: "read"}
	input.Operations = append(input.Operations, Operation{Identity: op, Target: Project, Provider: ProviderRequired, ProviderAction: "read_metadata"})
	input.Workspaces[0].Grants[0].Operations = append(input.Workspaces[0].Grants[0].Operations, op)
	e, err := newEvaluator(input)
	if err != nil {
		t.Fatal(err)
	}
	req.Operation, req.Target.AttachmentID = op, ""
	decision(t, e, req, authorization.Deny)
}

func TestProviderSnapshotRejectsAmbiguousOrInvalidDeclarations(t *testing.T) {
	input, req, _, _ := fixture()
	input.Operations[0].Provider = ProviderRequired
	if _, err := newEvaluator(input); err == nil {
		t.Fatal("accepted provider operation without action")
	}
	input.Operations[0].ProviderAction = "read_metadata"
	input.Attachments[0].IdentityVerified = true
	if _, err := newEvaluator(input); err == nil {
		t.Fatal("accepted malformed verified identity")
	}
	input.Attachments[0].Identity = providerIdentity("cloud", "1")
	capability := ProviderCapability{Principal: req.Principal, Identity: input.Attachments[0].Identity, Action: "read_metadata", Verified: true, Active: true}
	input.ProviderCapabilities = []ProviderCapability{capability, capability}
	if _, err := newEvaluator(input); err == nil {
		t.Fatal("accepted duplicate evidence")
	}
}
