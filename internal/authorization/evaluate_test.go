package authorization

import (
	"context"
	"errors"
	"testing"
)

type evaluatorFunc func(context.Context, Request) (Decision, error)

func (f evaluatorFunc) Evaluate(ctx context.Context, request Request) (Decision, error) {
	return f(ctx, request)
}

func validTestRequest() Request {
	return Request{
		InstanceID: "instance-1", PolicyEpoch: "epoch-1",
		Principal:       Principal{Kind: "user", ID: "user-1"},
		Target:          Target{WorkspaceID: "workspace-1", ProjectID: "project-1", AttachmentID: "repo-1"},
		Operation:       Operation{ID: "repository.read", Version: 1, Action: "read"},
		Execution:       Execution{Actor: Principal{Kind: "worker", ID: "worker-1"}, HostID: "host-1", RunID: "run-1", WorkerID: "worker-1", RequestedScope: []string{"repo-1"}},
		ArgumentsDigest: ArgumentDigest{Version: 1, Algorithm: "sha256", Value: "digest"},
	}
}

func TestEvaluateValidDecisions(t *testing.T) {
	for _, outcome := range []Outcome{Allow, Deny} {
		t.Run("zero digest "+string(outcome), func(t *testing.T) {
			request := validTestRequest()
			request.ArgumentsDigest = ArgumentDigest{}
			want := Decision{Outcome: outcome, Revision: "r", InstanceID: request.InstanceID, PolicyEpoch: request.PolicyEpoch}
			got, err := Evaluate(context.Background(), evaluatorFunc(func(context.Context, Request) (Decision, error) { return want, nil }), request)
			if err != nil || got != want {
				t.Fatalf("zero optional digest: %+v, %v", got, err)
			}
		})
	}
	t.Run("valid replacement character", func(t *testing.T) {
		request := validTestRequest()
		request.Target.AttachmentID = "repo-\ufffd"
		decision, err := Evaluate(context.Background(), evaluatorFunc(func(_ context.Context, received Request) (Decision, error) {
			if received.Target.AttachmentID != request.Target.AttachmentID {
				t.Fatal("valid identifier changed")
			}
			return Decision{Outcome: Allow, Revision: "r", InstanceID: request.InstanceID, PolicyEpoch: request.PolicyEpoch}, nil
		}), request)
		if err != nil || decision.Outcome != Allow {
			t.Fatalf("valid Unicode rejected: %+v, %v", decision, err)
		}
	})
	for _, outcome := range []Outcome{Allow, ApprovalRequired, Deny} {
		t.Run(string(outcome), func(t *testing.T) {
			request := validTestRequest()
			request.Recipient = Principal{Kind: "user", ID: "recipient-1"}
			request.ExpectedRevision = "revision-1"
			if outcome == Allow {
				request.ApprovalID = "approval-1"
			}
			want := Decision{Outcome: outcome, Revision: "revision-1", InstanceID: request.InstanceID, PolicyEpoch: request.PolicyEpoch}
			got, err := Evaluate(context.Background(), evaluatorFunc(func(_ context.Context, received Request) (Decision, error) {
				if received.Principal != request.Principal || received.Recipient != request.Recipient || received.Target != request.Target || received.Operation != request.Operation {
					t.Fatal("request was not passed to evaluator")
				}
				return want, nil
			}), request)
			if err != nil || got != want {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
	request := validTestRequest()
	request.Target.ProjectID, request.Target.AttachmentID = "", ""
	request.Execution = Execution{Actor: request.Principal}
	got, err := Evaluate(context.Background(), evaluatorFunc(func(context.Context, Request) (Decision, error) {
		return Decision{Outcome: Allow, Revision: "revision-1", InstanceID: request.InstanceID, PolicyEpoch: request.PolicyEpoch}, nil
	}), request)
	if err != nil || got.Outcome != Allow {
		t.Fatalf("workspace-only request: %+v, %v", got, err)
	}
}

func TestEvaluateRejectsInvalidRequests(t *testing.T) {
	invalidUTF8 := string([]byte{'x', 0xff})
	cases := []struct {
		name   string
		change func(*Request)
	}{
		{"instance", func(r *Request) { r.InstanceID = "" }},
		{"policy epoch", func(r *Request) { r.PolicyEpoch = "" }},
		{"principal kind", func(r *Request) { r.Principal.Kind = "" }},
		{"principal id", func(r *Request) { r.Principal.ID = " " }},
		{"recipient missing id", func(r *Request) { r.Recipient = Principal{Kind: "user"} }},
		{"recipient missing kind", func(r *Request) { r.Recipient = Principal{ID: "recipient"} }},
		{"recipient invalid kind", func(r *Request) { r.Recipient = Principal{Kind: " ", ID: "recipient"} }},
		{"recipient invalid id", func(r *Request) { r.Recipient = Principal{Kind: "user", ID: "recipient\n"} }},
		{"workspace", func(r *Request) { r.Target.WorkspaceID = "" }},
		{"attachment without project", func(r *Request) { r.Target.ProjectID = "" }},
		{"operation", func(r *Request) { r.Operation.ID = "" }},
		{"operation version", func(r *Request) { r.Operation.Version = 0 }},
		{"action", func(r *Request) { r.Operation.Action = "" }},
		{"worker without run", func(r *Request) { r.Execution.RunID = "" }},
		{"actor omitted", func(r *Request) { r.Execution.Actor = Principal{} }},
		{"partial actor", func(r *Request) { r.Execution.Actor.ID = "" }},
		{"worker without worker id", func(r *Request) { r.Execution.WorkerID = "" }},
		{"worker id mismatch", func(r *Request) { r.Execution.Actor.ID = "other" }},
		{"direct actor claiming worker", func(r *Request) { r.Execution.Actor = r.Principal }},
		{"unrelated direct actor", func(r *Request) { r.Execution.WorkerID = ""; r.Execution.Actor = Principal{Kind: "user", ID: "other"} }},
		{"invalid host", func(r *Request) { r.Execution.HostID = " bad" }},
		{"invalid scope", func(r *Request) { r.Execution.RequestedScope = []string{""} }},
		{"invalid approval", func(r *Request) { r.ApprovalID = "\n" }},
		{"approval without digest", func(r *Request) { r.ApprovalID = "approval"; r.ArgumentsDigest = ArgumentDigest{} }},
		{"approval without revision", func(r *Request) { r.ApprovalID = "approval"; r.ExpectedRevision = "" }},
		{"invalid revision", func(r *Request) { r.ExpectedRevision = " " }},
		{"invalid instance UTF-8", func(r *Request) { r.InstanceID = invalidUTF8 }},
		{"invalid principal UTF-8", func(r *Request) { r.Principal.ID = invalidUTF8 }},
		{"invalid attachment UTF-8", func(r *Request) { r.Target.AttachmentID = invalidUTF8 }},
		{"invalid scope UTF-8", func(r *Request) { r.Execution.RequestedScope = []string{invalidUTF8} }},
		{"invalid operation UTF-8", func(r *Request) { r.Operation.ID = invalidUTF8 }},
		{"invalid approval UTF-8", func(r *Request) { r.ApprovalID = invalidUTF8; r.ExpectedRevision = "r" }},
		{"invalid optional digest UTF-8", func(r *Request) { r.ArgumentsDigest.Value = invalidUTF8 }},
		{"optional digest without version", func(r *Request) { r.ArgumentsDigest.Version = 0 }},
		{"optional digest without algorithm", func(r *Request) { r.ArgumentsDigest.Algorithm = "" }},
		{"optional digest without value", func(r *Request) { r.ArgumentsDigest.Value = "" }},
		{"invalid digest UTF-8", func(r *Request) {
			r.ApprovalID = "approval"
			r.ExpectedRevision = "r"
			r.ArgumentsDigest.Value = invalidUTF8
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := validTestRequest()
			tc.change(&request)
			got, err := Evaluate(context.Background(), evaluatorFunc(func(context.Context, Request) (Decision, error) {
				t.Fatal("invalid request reached evaluator")
				return Decision{}, nil
			}), request)
			if got.Outcome != Deny || !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func TestEvaluateRejectsEvaluatorFailures(t *testing.T) {
	request := validTestRequest()
	check := func(t *testing.T, decision Decision, evaluateErr, want error) {
		t.Helper()
		got, err := Evaluate(context.Background(), evaluatorFunc(func(context.Context, Request) (Decision, error) {
			return decision, evaluateErr
		}), request)
		if got.Outcome != Deny || !errors.Is(err, want) {
			t.Fatalf("got %+v, %v; expected %v", got, err, want)
		}
	}
	t.Run("error", func(t *testing.T) { check(t, Decision{Outcome: Allow, Revision: "r"}, ErrUnavailable, ErrUnavailable) })
	t.Run("unknown outcome", func(t *testing.T) { check(t, Decision{Outcome: "unknown", Revision: "r"}, nil, ErrInvalidDecision) })
	t.Run("allow without revision", func(t *testing.T) { check(t, Decision{Outcome: Allow}, nil, ErrInvalidDecision) })
	t.Run("approval without revision", func(t *testing.T) { check(t, Decision{Outcome: ApprovalRequired}, nil, ErrInvalidDecision) })
	t.Run("allow with invalid UTF-8 revision", func(t *testing.T) {
		check(t, Decision{Outcome: Allow, Revision: string([]byte{'r', 0xff}), InstanceID: request.InstanceID, PolicyEpoch: request.PolicyEpoch}, nil, ErrInvalidDecision)
	})
	t.Run("deny with invalid UTF-8 reason", func(t *testing.T) {
		check(t, Decision{Outcome: Deny, Reason: string([]byte{'x', 0xff})}, nil, ErrInvalidDecision)
	})
	t.Run("allow with wrong epoch", func(t *testing.T) {
		check(t, Decision{Outcome: Allow, Revision: "r", InstanceID: request.InstanceID, PolicyEpoch: "another-epoch"}, nil, ErrInvalidDecision)
	})
	t.Run("allow with wrong instance", func(t *testing.T) {
		check(t, Decision{Outcome: Allow, Revision: "r", InstanceID: "other", PolicyEpoch: request.PolicyEpoch}, nil, ErrInvalidDecision)
	})
	t.Run("stale revision", func(t *testing.T) {
		request.ExpectedRevision = "old"
		check(t, Decision{Outcome: Allow, Revision: "new"}, nil, ErrStaleRevision)
	})
	request = validTestRequest()
	request.ArgumentsDigest = ArgumentDigest{}
	t.Run("approval without digest", func(t *testing.T) {
		check(t, Decision{Outcome: ApprovalRequired, Revision: "r", InstanceID: request.InstanceID, PolicyEpoch: request.PolicyEpoch}, nil, ErrInvalidRequest)
	})
}

func TestEvaluateHandlesCancellationAndUnavailableEvaluator(t *testing.T) {
	request := validTestRequest()
	var absent evaluatorFunc
	for _, evaluator := range []Evaluator{nil, absent} {
		got, err := Evaluate(context.Background(), evaluator, request)
		if got.Outcome != Deny || !errors.Is(err, ErrUnavailable) {
			t.Fatalf("nil evaluator: %+v, %v", got, err)
		}
	}
	got, err := Evaluate(nil, absent, request)
	if got.Outcome != Deny || !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("nil context: %+v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err = Evaluate(ctx, absent, request)
	if got.Outcome != Deny || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled before evaluation: %+v, %v", got, err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	got, err = Evaluate(ctx, evaluatorFunc(func(context.Context, Request) (Decision, error) {
		cancel()
		return Decision{Outcome: Allow, Revision: "r"}, nil
	}), request)
	if got.Outcome != Deny || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled during evaluation: %+v, %v", got, err)
	}
}
