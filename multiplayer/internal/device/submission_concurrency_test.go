package device

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/control"
)

func TestNewSubmissionProceedsWhileUnrelatedReceiptWaits(t *testing.T) {
	a := newRequester(t, []control.Resource{{ID: "workspace", Actions: []string{"agent.handoff"}}},
		false, func(control.Child, json.RawMessage) any {
			return map[string]any{"state": "delivered", "deliveredAt": "2026-11-28T18:00:00Z"}
		})
	h := a.Handler()
	in := input{Resource: "workspace", Capability: "agent.handoff",
		Payload: json.RawMessage(`{"title":"Verify","task":"Verify the workspace"}`)}
	raw, errText := call(t, h, "send", in)
	var previous struct{ Request string }
	if err := json.Unmarshal(raw, &previous); errText != "" || err != nil || previous.Request == "" {
		t.Fatalf("seed request: %s %s", raw, errText)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var oldReads atomic.Int32
	relay := a.http.Transport.(relayTransport)
	a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/submissions/"+previous.Request {
			if oldReads.Add(1) == 1 {
				close(entered)
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		relay.ServeHTTP(w, r)
	})}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	history := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "POST", "/tray/sent", strings.NewReader("{}")))
		history <- w
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("history did not reach the old receipt")
	}

	s, err := a.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := a.receipt(canceled, s, previous.Request); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled same-ID receipt: %v", err)
	}
	if oldReads.Load() != 1 {
		t.Fatalf("canceled same-ID receipt reached the relay (%d reads)", oldReads.Load())
	}

	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	fresh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "POST", "/tray/send", strings.NewReader(string(data))))
		fresh <- w
	}()
	select {
	case w := <-fresh:
		var response struct {
			Data struct{ Request, Status string }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil ||
			response.Data.Request == "" || response.Data.Request == previous.Request || response.Data.Status != "completed" {
			t.Fatalf("fresh handoff did not finish before releasing history: %s", w.Body)
		}
	case <-ctx.Done():
		t.Fatal("fresh handoff waited for the unrelated history receipt")
	}
	close(release)
	select {
	case w := <-history:
		var response struct{ OK bool }
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || !response.OK {
			t.Fatalf("old history did not finish after release: %s", w.Body)
		}
	case <-ctx.Done():
		t.Fatal("old history did not complete")
	}
	a.submissionMu.Lock()
	defer a.submissionMu.Unlock()
	if len(a.submissionGates) != 0 {
		t.Fatalf("idle gates retained: %d", len(a.submissionGates))
	}
}

func TestSubmissionGateCancelsWaitersAndRetiresAfterRelease(t *testing.T) {
	var a Agent
	path := filepath.Join(t.TempDir(), "submission.json")
	held, err := a.lockSubmission(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	canceled, stop := context.WithCancel(t.Context())
	stop()
	if next, err := a.lockSubmission(canceled, path); !errors.Is(err, context.Canceled) {
		if next != nil {
			next()
		}
		held()
		t.Fatalf("canceled waiter passed a held gate: %v", err)
	}
	held()
	if next, err := a.lockSubmission(canceled, path); !errors.Is(err, context.Canceled) {
		if next != nil {
			next()
		}
		t.Fatalf("canceled waiter passed a free gate: %v", err)
	}
	a.submissionMu.Lock()
	defer a.submissionMu.Unlock()
	if len(a.submissionGates) != 0 {
		t.Fatalf("idle gates retained: %d", len(a.submissionGates))
	}
}
