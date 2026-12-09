package authorization

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalidRequest  = errors.New("invalid authorization request")
	ErrInvalidDecision = errors.New("invalid authorization decision")
)

// Evaluate validates a service-resolved request and an evaluator's decision.
// The evaluator must verify that targets exist, read the policy and revision
// atomically, and match an approval to its principal, operation, target,
// execution scope, arguments and policy revision. This function cannot prove
// those obligations. Callers must re-evaluate before execution and use a
// separate result-sharing action for the current recipient at delivery.
// Every failure returns a denial and an error.
func Evaluate(ctx context.Context, evaluator Evaluator, request Request) (Decision, error) {
	denied := Decision{Outcome: Deny}
	if ctx == nil {
		return denied, ErrInvalidRequest
	}
	if err := ctx.Err(); err != nil {
		return denied, err
	}
	if evaluator == nil || isNilEvaluator(evaluator) {
		return denied, ErrUnavailable
	}
	if !validRequest(request) {
		return denied, ErrInvalidRequest
	}
	decision, err := evaluator.Evaluate(ctx, request)
	if err != nil {
		return denied, err
	}
	if err := ctx.Err(); err != nil {
		return denied, err
	}
	if decision.Outcome != Allow && decision.Outcome != ApprovalRequired && decision.Outcome != Deny {
		return denied, ErrInvalidDecision
	}
	if !utf8.ValidString(decision.Revision) || !utf8.ValidString(decision.InstanceID) || !utf8.ValidString(decision.PolicyEpoch) || !utf8.ValidString(decision.Reason) {
		return denied, ErrInvalidDecision
	}
	if request.ExpectedRevision != "" && request.ExpectedRevision != decision.Revision {
		return denied, ErrStaleRevision
	}
	if (decision.Outcome == Allow || decision.Outcome == ApprovalRequired) && !validValue(decision.Revision) {
		return denied, ErrInvalidDecision
	}
	if (decision.Outcome == Allow || decision.Outcome == ApprovalRequired) && (decision.InstanceID != request.InstanceID || decision.PolicyEpoch != request.PolicyEpoch) {
		return denied, ErrInvalidDecision
	}
	if decision.Outcome == ApprovalRequired && !validDigest(request.ArgumentsDigest) {
		return denied, ErrInvalidRequest
	}
	return decision, nil
}

func isNilEvaluator(evaluator Evaluator) bool {
	value := reflect.ValueOf(evaluator)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func validValue(value string) bool {
	if value == "" || !utf8.ValidString(value) || strings.TrimSpace(value) != value {
		return false
	}
	return !strings.ContainsFunc(value, unicode.IsControl)
}

func optionalValue(value string) bool { return value == "" || validValue(value) }

func validDigest(digest ArgumentDigest) bool {
	return digest.Version > 0 && validValue(digest.Algorithm) && validValue(digest.Value)
}

func validRequest(request Request) bool {
	if !validValue(request.InstanceID) || !validValue(request.PolicyEpoch) || !validValue(request.Principal.Kind) || !validValue(request.Principal.ID) ||
		(request.Recipient != (Principal{}) && (!validValue(request.Recipient.Kind) || !validValue(request.Recipient.ID))) ||
		!validValue(request.Target.WorkspaceID) || !optionalValue(request.Target.ProjectID) ||
		!optionalValue(request.Target.AttachmentID) || (request.Target.AttachmentID != "" && request.Target.ProjectID == "") ||
		!validValue(request.Operation.ID) || request.Operation.Version < 1 || !validValue(request.Operation.Action) ||
		!validValue(request.Execution.Actor.Kind) || !validValue(request.Execution.Actor.ID) ||
		!optionalValue(request.Execution.HostID) || !optionalValue(request.Execution.RunID) ||
		!optionalValue(request.Execution.WorkerID) || (request.Execution.WorkerID != "" && request.Execution.RunID == "") ||
		!optionalValue(request.ApprovalID) || !optionalValue(request.ExpectedRevision) {
		return false
	}
	if request.Execution.Actor.Kind == "worker" {
		if request.Execution.WorkerID == "" || request.Execution.Actor.ID != request.Execution.WorkerID {
			return false
		}
	} else if request.Execution.Actor != request.Principal || request.Execution.WorkerID != "" {
		return false
	}
	if request.ApprovalID != "" && (request.ExpectedRevision == "" || !validDigest(request.ArgumentsDigest)) {
		return false
	}
	if request.ArgumentsDigest != (ArgumentDigest{}) && !validDigest(request.ArgumentsDigest) {
		return false
	}
	for _, scope := range request.Execution.RequestedScope {
		if !validValue(scope) {
			return false
		}
	}
	return true
}
