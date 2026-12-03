package workspacepolicy

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"agentcommander/internal/authorization"
)

// LiveEvidence is a service-verified snapshot. Generation must change when
// any fact changes. PolicyRevision binds the facts to the static policy used
// to construct them. Credentials and raw sensitive arguments do not belong
// in this structure.
type LiveEvidence struct {
	InstanceID           string
	Generation           uint64
	PolicyEpoch          string
	PolicyRevision       uint64
	Principals           []Principal
	Attachments          []AttachmentEvidence
	Hosts                []Host
	Runs                 []Run
	Workers              []Worker
	ProviderCapabilities []ProviderCapability
	Approvals            []Approval
}

// AttachmentEvidence verifies a project-specific attachment's current
// provider identity. A path, mutable locator or caller claim is not evidence.
type AttachmentEvidence struct {
	ID        string
	ProjectID string
	Identity  RepositoryIdentity
	Verified  bool
	Active    bool
}

// EvidenceSource is implemented by a trusted service publisher. It must
// construct identities and execution scope from authenticated service state,
// not request-provided fields. WithSnapshot holds its authoritative read gate
// until the callback returns; every evidence writer must use the same gate.
// Lock order is policy store, then evidence. The callback must be bounded and
// neither it nor the source may re-enter the policy store or perform network IO.
type EvidenceSource interface {
	WithSnapshot(context.Context, PolicyVersion, func(LiveEvidence) error) error
}

// Runtime evaluates protected policy together with current verified evidence.
// It does not itself establish identity, reserve an approval, fence a write,
// or authorize result sharing. The caller must enforce those boundaries.
type Runtime struct {
	policy   *Persisted
	evidence EvidenceSource
}

func NewRuntime(policy *Persisted, source EvidenceSource) (*Runtime, error) {
	if policy == nil || policy.store == nil || source == nil {
		return nil, errors.New("policy and trusted evidence source are required")
	}
	value := reflect.ValueOf(source)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		if value.IsNil() {
			return nil, errors.New("policy and trusted evidence source are required")
		}
	}
	return &Runtime{policy: policy, evidence: source}, nil
}

// Evaluate obtains a point-in-time decision under the policy and evidence
// gates. It does not reserve authority after the gates are released: callers
// must independently fence and reauthorize execution and result delivery.
func (r *Runtime) Evaluate(ctx context.Context, request authorization.Request) (authorization.Decision, error) {
	return r.evaluate(ctx, request, nil)
}

// witnessedVersion is supplied only while the unique coordinator holds its
// gate. The comparison is made within the same protected view as evaluation.
func (r *Runtime) evaluate(ctx context.Context, request authorization.Request, witnessedVersion *PolicyVersion) (authorization.Decision, error) {
	denied := authorization.Decision{Outcome: authorization.Deny}
	if ctx == nil {
		return denied, authorization.ErrInvalidRequest
	}
	if err := ctx.Err(); err != nil {
		return denied, err
	}
	if r == nil || r.policy == nil || r.evidence == nil {
		return denied, authorization.ErrUnavailable
	}
	request.Execution.RequestedScope = cloneScope(request.Execution.RequestedScope)
	if err := r.policy.checkInstance(); err != nil {
		return denied, err
	}
	decision := denied
	var callbackErr error
	err := r.policy.store.View(ctx, policyRecord, policySizeLimit, func(raw []byte, exists bool) error {
		evaluate := func() error {
			if !exists {
				return ErrPolicyNotInitialized
			}
			static, epoch, err := decodePolicyDocument(raw, r.policy.instanceID)
			if err != nil {
				return err
			}
			var doc policyDocument
			if err := json.Unmarshal(raw, &doc); err != nil {
				return ErrInvalidStoredPolicy
			}
			if doc.Version == 2 && witnessedVersion == nil {
				return ErrMutationWitnessRequired
			}
			if doc.Version != 2 && witnessedVersion != nil {
				return ErrMutationWitnessRequired
			}
			version := PolicyVersion{InstanceID: r.policy.instanceID, Epoch: epoch, Revision: static.Revision}
			if witnessedVersion != nil && version != *witnessedVersion {
				return authorization.ErrStaleRevision
			}
			if request.InstanceID == "" || request.InstanceID != r.policy.instanceID || request.PolicyEpoch == "" || request.PolicyEpoch != epoch {
				return authorization.ErrInvalidRequest
			}
			calls := 0
			var evidenceErr error
			err = r.evidence.WithSnapshot(ctx, version, func(evidence LiveEvidence) error {
				calls++
				if calls != 1 {
					evidenceErr = authorization.ErrUnavailable
					return evidenceErr
				}
				if err := ctx.Err(); err != nil {
					evidenceErr = err
					return err
				}
				if evidence.InstanceID != version.InstanceID || evidence.PolicyEpoch != version.Epoch || evidence.Generation == 0 || evidence.PolicyRevision != version.Revision || !validPolicyUTF8(reflect.ValueOf(evidence)) {
					evidenceErr = authorization.ErrStaleRevision
					return evidenceErr
				}
				rawEvidence, err := json.Marshal(evidence)
				if err != nil || int64(len(rawEvidence)) > policySizeLimit {
					evidenceErr = authorization.ErrUnavailable
					return evidenceErr
				}
				var frozen LiveEvidence
				if err := json.Unmarshal(rawEvidence, &frozen); err != nil {
					evidenceErr = authorization.ErrUnavailable
					return evidenceErr
				}
				decision, evidenceErr = evaluateEvidence(ctx, request, static, frozen)
				return evidenceErr
			})
			if evidenceErr != nil {
				return evidenceErr
			}
			if err != nil {
				if err == ctx.Err() && (err == context.Canceled || err == context.DeadlineExceeded) {
					return err
				}
				return errors.Join(authorization.ErrUnavailable, err)
			}
			if calls != 1 {
				return authorization.ErrUnavailable
			}
			return ctx.Err()
		}
		callbackErr = evaluate()
		return callbackErr
	})
	if callbackErr != nil {
		// Preserve separate store failures instead of masking them with a
		// request-local callback error or cancellation.
		if err != nil && err != callbackErr && err != ctx.Err() {
			return denied, errors.Join(authorization.ErrUnavailable, callbackErr, err)
		}
		return denied, callbackErr
	}
	if err != nil {
		return denied, errors.Join(authorization.ErrUnavailable, err)
	}
	return decision, nil
}

func evaluateEvidence(ctx context.Context, request authorization.Request, static Snapshot, evidence LiveEvidence) (authorization.Decision, error) {
	denied := authorization.Decision{Outcome: authorization.Deny}
	principals := make(map[authorization.Principal]Principal, len(evidence.Principals))
	for _, principal := range evidence.Principals {
		if principal.Identity.Kind == "" || principal.Identity.ID == "" {
			return denied, authorization.ErrUnavailable
		}
		if _, exists := principals[principal.Identity]; exists {
			return denied, authorization.ErrUnavailable
		}
		principals[principal.Identity] = principal
	}
	for i := range static.Principals {
		live, exists := principals[static.Principals[i].Identity]
		static.Principals[i].Verified = static.Principals[i].Verified && exists && live.Verified
		static.Principals[i].Active = static.Principals[i].Active && exists && live.Active
	}
	attachments := make(map[string]AttachmentEvidence, len(evidence.Attachments))
	for _, attachment := range evidence.Attachments {
		if attachment.ID == "" || attachment.ProjectID == "" {
			return denied, authorization.ErrUnavailable
		}
		if _, exists := attachments[attachment.ID]; exists {
			return denied, authorization.ErrUnavailable
		}
		attachments[attachment.ID] = attachment
	}
	verified := make(map[string]bool, len(static.Attachments))
	for i := range static.Attachments {
		attachment := &static.Attachments[i]
		live, exists := attachments[attachment.ID]
		attachment.IdentityVerified = attachment.IdentityVerified && exists && live.Verified && live.Active && live.ProjectID == attachment.ProjectID && live.Identity == attachment.Identity && validRepositoryIdentity(attachment.Identity)
		verified[attachment.ID] = attachment.IdentityVerified
	}
	static.Hosts, static.Runs, static.Workers = evidence.Hosts, evidence.Runs, evidence.Workers
	static.ProviderCapabilities, static.Approvals = evidence.ProviderCapabilities, evidence.Approvals
	evaluator, err := newEvaluator(static)
	if err != nil {
		return denied, errors.Join(authorization.ErrUnavailable, err)
	}
	compiled := evaluator.current.Load()
	if op, found := compiled.operations[request.Operation]; found {
		if request.Target.AttachmentID != "" && !verified[request.Target.AttachmentID] {
			return denied, nil
		}
		for _, id := range compiled.selectedAttachments(request, op) {
			if !verified[id] {
				return denied, nil
			}
		}
	}
	decision, err := evaluator.evaluateRequest(ctx, request)
	if err != nil {
		return denied, err
	}
	return decision, nil
}

var _ authorization.Evaluator = (*Runtime)(nil)
