package service

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"agentcommander/internal/toolregistry"
)

// Block select evaluation after the waiter releases s.mu, so the test can
// record an owner answer while cancellation or the deadline is ready.
type approvalWaitBarrier struct {
	context.Context
	once    sync.Once
	entered chan struct{}
	resume  chan struct{}
}

func (c *approvalWaitBarrier) Done() <-chan struct{} {
	c.once.Do(func() {
		close(c.entered)
		<-c.resume
	})
	return c.Context.Done()
}

func TestApprovalWaitEndRacesRecordedOwnerAnswerInMemory(t *testing.T) {
	for _, tc := range []struct {
		name, wantBy string
		wait         time.Duration
		cancel       bool
		allowed      bool
	}{
		{"cancelled", "cancelled", time.Hour, true, false},
		{"expired", "expired", 0, false, false},
		{"owner allow", "", time.Hour, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := &Run{ID: "memory-run"}
			s := newSectionTestService(nil, run)
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx := &approvalWaitBarrier{Context: base, entered: make(chan struct{}), resume: make(chan struct{})}
			type answer struct {
				allowed bool
				refusal ToolRefusal
			}
			result := make(chan answer, 1)
			writes := 0
			persist := func() error { writes++; return nil }
			go func() {
				allowed, refusal := s.awaitToolApprovalWithPersist(ctx, toolregistry.Scope{RunID: run.ID, WorkerID: "worker", ProjectPath: "/synthetic"}, nil,
					toolregistry.Descriptor{ID: "test.write", Version: 1, Action: toolregistry.Write}, map[string]any{}, tc.wait, persist)
				result <- answer{allowed, refusal}
			}()
			select {
			case <-ctx.entered:
			case <-time.After(5 * time.Second):
				close(ctx.resume)
				t.Fatal("approval waiter did not reach the barrier")
			}
			s.mu.Lock()
			if len(run.Requests) != 1 || s.controlChanged == nil {
				s.mu.Unlock()
				close(ctx.resume)
				t.Fatal("approval was not waiting")
			}
			q := run.Requests[0]
			req := &http.Request{Header: make(http.Header)}
			if err := s.checkToolApprovalReply(req, "", q); err != nil {
				s.mu.Unlock()
				close(ctx.resume)
				t.Fatalf("owner reply refused: %v", err)
			}
			if tc.cancel {
				cancel()
			}
			q.Status, q.Answer = "answered", toolApprovalAllow
			close(s.controlChanged)
			s.controlChanged = nil
			s.mu.Unlock()
			close(ctx.resume)
			select {
			case got := <-result:
				if got.allowed != tc.allowed || got.refusal.Refused.By != tc.wantBy {
					t.Fatalf("allowed=%v refusal=%+v", got.allowed, got.refusal)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("approval waiter did not finish")
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if q.Status != "answered" || q.Answer != toolApprovalAllow || len(s.needsYouState().toolApprovals) != 0 || writes != 1 {
				t.Fatalf("answer=%s/%s active=%d writes=%d", q.Status, q.Answer, len(s.needsYouState().toolApprovals), writes)
			}
		})
	}
}
