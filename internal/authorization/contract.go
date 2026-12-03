// Package authorization defines the contract between authenticated operations
// and the workspace policy owner. It does not establish caller identity.
package authorization

import (
	"context"
	"errors"
)

const ContractVersion = 1

// Principal identifies the caller verified by the service. A client-supplied
// name, path, address, or session ID cannot establish this identity.
type Principal struct {
	Kind string
	ID   string
}

// Target contains stable resource IDs resolved by the service before policy
// evaluation. An attachment is scoped to its project.
type Target struct {
	WorkspaceID  string
	ProjectID    string
	AttachmentID string
}

type Operation struct {
	ID      string
	Version int
	Action  string
}

// Execution records the execution context supplied by a trusted service
// adapter. Actor is independently verified from the invoking credential,
// separate from the initiating Principal. Merely accepting actor fields from
// request data does not authenticate them; runtime credential-to-actor
// attestation remains required. Requested
// scope is a set of project attachment IDs and does not grant access. A nil
// scope is omitted; an explicitly empty scope authorizes no attachments. At
// launch, the service must resolve an omitted scope before recording it.
type Execution struct {
	Actor          Principal
	HostID         string
	RunID          string
	WorkerID       string
	RequestedScope []string
}

// ArgumentDigest is calculated by the service from the operation's canonical
// arguments. Version identifies the canonicalization contract.
type ArgumentDigest struct {
	Version   int
	Algorithm string
	Value     string
}

type Request struct {
	// InstanceID identifies the service instance verified by the trusted
	// adapter. It is required by runtime policy and bound into approvals.
	InstanceID string
	// PolicyEpoch is a service-verified policy generation, distinct from its
	// numeric revision and renewed when an instance initializes new policy.
	PolicyEpoch string
	Principal   Principal
	// Recipient, when present, is independently verified by the service.
	// It identifies the recipient of a result-sharing operation.
	Recipient Principal
	Target    Target
	Operation Operation
	Execution Execution
	// ArgumentsDigest identifies the canonical operation arguments, computed
	// by the service. It binds any approval to the exact requested operation.
	ArgumentsDigest ArgumentDigest
	// ApprovalID identifies a service-verified approval to re-evaluate. It is
	// empty when the request has no approval.
	ApprovalID string
	// ExpectedRevision is set when resuming a decision or approval. An empty
	// value asks for a decision at the current revision.
	ExpectedRevision string
}

type Outcome string

const (
	Allow            Outcome = "allow"
	ApprovalRequired Outcome = "approval_required"
	Deny             Outcome = "deny"
)

type Decision struct {
	Outcome     Outcome
	Revision    string
	InstanceID  string
	PolicyEpoch string
	Reason      string
}

var (
	ErrUnavailable   = errors.New("authorization evaluator unavailable")
	ErrStaleRevision = errors.New("authorization policy revision changed")
)

// Evaluator makes a decision against current policy. The principal identifies
// the verified initiating caller; worker identities are execution context.
// It must verify the service instance and policy epoch, check that targets
// exist, compare ExpectedRevision atomically with the evaluated policy, and
// bind an approval to the instance, epoch, principal, operation,
// target, recipient, execution scope, versioned argument digest and policy revision.
// Re-evaluate approvals before execution. At sensitive delivery, evaluate a
// distinct result-sharing action for the current recipient and target.
// Cancellation, errors and unknown outcomes grant no authorization.
type Evaluator interface {
	Evaluate(context.Context, Request) (Decision, error)
}
