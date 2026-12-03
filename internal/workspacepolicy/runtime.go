package workspacepolicy

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"agentcommander.network/hostkit/privatestore"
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
// A source invokes the callback at most once, synchronously, without retaining
// it; a successful call invokes it exactly once. It must bound evidence before
// passing it in, because validation and JSON encoding traverse it before the
// encoded-size check. These obligations are not enforced against an untrusted
// source. Lock order is policy store, then evidence. The callback must be bounded and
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
func sameRuntimeError(a, b error) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	av, bv := reflect.ValueOf(a), reflect.ValueOf(b)
	return av.Comparable() && bv.Comparable() && a == b
}

type viewCallbackFailure struct{ cause error }

func (e *viewCallbackFailure) Error() string { return e.cause.Error() }
func (e *viewCallbackFailure) Unwrap() error { return e.cause }

type runtimeViewFailure struct {
	cause            error
	cancellationOnly bool
}

func (e *runtimeViewFailure) Error() string { return e.cause.Error() }
func (e *runtimeViewFailure) Unwrap() error { return e.cause }

func (r *Runtime) evaluate(ctx context.Context, request authorization.Request, witnessedVersion *PolicyVersion) (authorization.Decision, error) {
	denied := authorization.Decision{Outcome: authorization.Deny}
	if ctx == nil {
		return denied, authorization.ErrInvalidRequest
	}
	if err := ctx.Err(); err != nil {
		if sameRuntimeError(err, context.Canceled) || sameRuntimeError(err, context.DeadlineExceeded) {
			return denied, &runtimeViewFailure{cause: err, cancellationOnly: true}
		}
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
	var token *viewCallbackFailure
	calls := 0
	err := r.policy.store.View(ctx, policyRecord, policySizeLimit, func(raw []byte, exists bool) error {
		calls++
		if calls != 1 {
			return authorization.ErrUnavailable
		}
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
			var evidenceToken *viewCallbackFailure
			err = r.evidence.WithSnapshot(ctx, version, func(evidence LiveEvidence) error {
				evidenceErr = func() error {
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
				}()
				if evidenceErr != nil {
					evidenceToken = &viewCallbackFailure{cause: evidenceErr}
					return evidenceToken
				}
				return nil
			})
			if evidenceErr != nil {
				got, ok := err.(*viewCallbackFailure)
				if !ok || got != evidenceToken {
					return errors.Join(authorization.ErrUnavailable, evidenceErr, err)
				}
				return evidenceErr
			}
			if err != nil {
				// A source may independently fail with the same cancellation
				// sentinel as the request. Only a callback token proves the
				// callback itself observed request cancellation.
				return errors.Join(authorization.ErrUnavailable, err)
			}
			if calls != 1 {
				return authorization.ErrUnavailable
			}
			return ctx.Err()
		}
		callbackErr = evaluate()
		if callbackErr != nil {
			token = &viewCallbackFailure{cause: callbackErr}
			return token
		}
		return nil
	})
	if err == nil && calls == 1 && callbackErr == nil {
		if canceled := ctx.Err(); canceled == nil {
			return decision, nil
		} else if sameRuntimeError(canceled, context.Canceled) || sameRuntimeError(canceled, context.DeadlineExceeded) {
			// A nil View result attests its callback and guard succeeded;
			// a later cancellation does not make the store uncertain.
			return denied, &runtimeViewFailure{cause: canceled, cancellationOnly: true}
		}
	}
	// A trusted InstanceStore returns this exact top-level type only after
	// invoking this View's callback and attempting its post-callback guard.
	// A nested error or a value supplied by an arbitrary store is not proof.
	v, structured := err.(*privatestore.ViewError)
	verified := structured && v != nil && calls == 1 && v.Revalidated && v.Revalidation == nil
	if verified {
		if token == nil {
			verified = v.Callback == nil
		} else {
			got, ok := v.Callback.(*viewCallbackFailure)
			verified = ok && got == token
		}
	}
	contextErr := ctx.Err()
	if verified && (v.Context == nil || (contextErr != nil && sameRuntimeError(v.Context, contextErr))) {
		canceled := sameRuntimeError(contextErr, context.Canceled) || sameRuntimeError(contextErr, context.DeadlineExceeded)
		if callbackErr == nil && canceled && sameRuntimeError(v.Context, contextErr) {
			return denied, &runtimeViewFailure{cause: err, cancellationOnly: true}
		}
		if canceled && sameRuntimeError(callbackErr, contextErr) && (v.Context == nil || sameRuntimeError(v.Context, contextErr)) {
			return denied, &runtimeViewFailure{cause: err, cancellationOnly: true}
		}
		if callbackErr != nil && contextErr == nil && v.Context == nil {
			return denied, callbackErr
		}
	}
	return denied, &runtimeViewFailure{cause: errors.Join(authorization.ErrUnavailable, callbackErr, err, contextErr)}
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
