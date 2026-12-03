package service

import (
	"testing"
	"time"
)

func TestApprovalWaitEndChecksSimultaneousSignals(t *testing.T) {
	deadline := time.Unix(100, 0)
	for _, tc := range []struct {
		name, ended, want string
		cancelled         bool
		now               time.Time
	}{
		{"active", "", "", false, deadline.Add(-time.Nanosecond)},
		{"change and cancellation", "", "cancelled", true, deadline.Add(-time.Nanosecond)},
		{"change and deadline", "", "expired", false, deadline},
		{"change after deadline", "", "expired", false, deadline.Add(time.Nanosecond)},
		{"selected expiry", "expired", "expired", true, deadline},
		{"selected cancellation", "cancelled", "cancelled", false, deadline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := approvalWaitEnd(tc.ended, tc.cancelled, deadline, tc.now); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// All inputs and outcomes are in memory; an observed end wins over an
// answer without erasing the owner's recorded response.
func TestResolveToolApprovalEndPrecedesAnswer(t *testing.T) {
	for _, tc := range []struct {
		name, ended, status, answer, digest string
		wantAllowed                         bool
		wantBy                              string
	}{
		{"allowed", "", "answered", toolApprovalAllow, "digest", true, ""},
		{"denied", "", "answered", toolApprovalDeny, "digest", false, "person"},
		{"wrong digest", "", "answered", toolApprovalAllow, "other", false, "cancelled"},
		{"cancelled with answer", "cancelled", "answered", toolApprovalAllow, "digest", false, "cancelled"},
		{"expired with answer", "expired", "answered", toolApprovalAllow, "digest", false, "expired"},
		{"cancelled pending", "cancelled", "pending", "", "digest", false, "cancelled"},
		{"expired pending", "expired", "pending", "", "digest", false, "expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := &Question{Status: tc.status, Answer: tc.answer, ToolCall: &ToolCallApproval{Digest: tc.digest}}
			allowed, refusal := resolveToolApproval(q, tc.ended, "digest", "question")
			if allowed != tc.wantAllowed || refusal.Refused.By != tc.wantBy {
				t.Fatalf("allowed=%v refusal=%+v", allowed, refusal)
			}
			if q.Status != tc.status || q.Answer != tc.answer || q.ToolCall.Digest != tc.digest {
				t.Fatalf("resolution changed recorded answer: %+v", q)
			}
		})
	}
}
