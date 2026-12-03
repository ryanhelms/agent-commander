package device

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/control"
)

func TestThreadResultRequiresCompletedVerifiedValue(t *testing.T) {
	for _, verb := range []string{"thread", "comment"} {
		t.Run(verb, func(t *testing.T) {
			value := map[string]any{"id": "confirmed"}
			got, err := threadResult(verb, map[string]any{"status": "completed", "value": value})
			if err != nil || got.(map[string]any)["id"] != "confirmed" {
				t.Fatalf("confirmed: %#v %v", got, err)
			}
			for _, tc := range []struct {
				name string
				row  map[string]any
				want string
			}{
				{"pending", map[string]any{"status": "pending"}, "pending"},
				{"queued", map[string]any{"status": "queued"}, "pending"},
				{"claimed", map[string]any{"status": "claimed"}, "pending"},
				{"processing", map[string]any{"status": "processing"}, "pending"},
				{"declined", map[string]any{"status": "declined", "value": map[string]any{"code": "blocked"}}, "declined"},
				{"denied", map[string]any{"status": "denied"}, "denied"},
				{"revoked", map[string]any{"status": "revoked"}, "revoked"},
				{"expired", map[string]any{"status": "expired"}, "expired"},
				{"failed", map[string]any{"status": "failed"}, "failed"},
				{"uncertain", map[string]any{"status": "uncertain"}, "uncertain"},
				{"absent", map[string]any{}, "unconfirmed"},
				{"unknown", map[string]any{"status": "future-state"}, "unconfirmed"},
				{"missing value", map[string]any{"status": "completed"}, "unconfirmed"},
				{"null value", map[string]any{"status": "completed", "value": nil}, "unconfirmed"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					got, err := threadResult(verb, tc.row)
					if got != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
						t.Fatalf("outcome: %#v %v, want %q", got, err, tc.want)
					}
					if strings.Contains(err.Error(), "may have been posted") != (verb == "comment") {
						t.Fatalf("wrong write uncertainty: %v", err)
					}
				})
			}
		})
	}
}

// Exercise the actual coordinator device route with a local fake relay. The
// fixture executes a comment while its receipt remains processing, modeling
// the case in which a response is not evidence that the comment did not run.
func TestCoordinatorThreadFailsClosedOnUnconfirmedRemoteOutcome(t *testing.T) {
	var childID string
	var comments atomic.Int32
	resources := []control.Resource{
		{ID: "alpha", Actions: []string{"agent.ask", "thread.comment", "thread.read"}},
		{ID: "beta", Actions: []string{"agent.ask", "thread.comment", "thread.read"}},
	}
	a := newRequester(t, resources, false, func(c control.Child, _ json.RawMessage) any {
		switch c.Action {
		case "agent.ask":
			childID = c.ID
			return map[string]string{"text": "answer"}
		case "thread.comment":
			comments.Add(1)
			return map[string]string{"id": "comment-1", "text": "posted"}
		case "thread.read":
			return map[string]any{"request": c.ID, "comments": []any{}}
		default:
			t.Errorf("unexpected action %s", c.Action)
			return nil
		}
	})
	p := coordinatorPeer(t, a)
	var initial struct{ Request string }
	p.must(t, t.Context(), "/tray/fanout", input{
		Targets: []Target{{Resource: "alpha", Action: "agent.ask"}, {Resource: "beta", Action: "agent.ask"}},
		Payload: json.RawMessage(`{"text":"question"}`),
	}, &initial)
	if initial.Request == "" || childID == "" {
		t.Fatal("missing original submission")
	}
	original := a.http.Transport.(relayTransport)
	var posts atomic.Int32
	mode := "confirmed"
	a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/submissions" {
			posts.Add(1)
		}
		if mode != "confirmed" && r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/submissions/") {
			rec := httptest.NewRecorder()
			original.ServeHTTP(rec, r)
			var sub control.Submission
			if err := json.Unmarshal(rec.Body.Bytes(), &sub); err != nil {
				t.Error(err)
				return
			}
			for i := range sub.Children {
				sub.Children[i].Status = mode
				sub.Children[i].Result = nil
			}
			_ = json.NewEncoder(w).Encode(sub)
			return
		}
		original.ServeHTTP(w, r)
	})}
	invoke := func(ctx context.Context, text string) (json.RawMessage, string) {
		return p.call(t, ctx, "/coordinator/thread", map[string]string{"request": childID, "text": text})
	}
	before := posts.Load()
	raw, why := invoke(t.Context(), "posted")
	if why != "" || !strings.Contains(string(raw), `"id":"comment-1"`) || posts.Load() != before+1 {
		t.Fatalf("confirmed: %s %q posts=%d", raw, why, posts.Load()-before)
	}
	for _, status := range []string{"denied", "completed", "future-state"} {
		t.Run(status, func(t *testing.T) {
			mode = status
			before := posts.Load()
			raw, why := invoke(t.Context(), "posted")
			want := "unconfirmed"
			if status == "denied" {
				want = "denied"
			}
			if len(raw) != 0 || !strings.Contains(why, want) || !strings.Contains(why, "may have been posted") || posts.Load() != before+1 {
				t.Fatalf("%s: %s %q posts=%d", status, raw, why, posts.Load()-before)
			}
		})
	}
	mode = "processing"
	before = posts.Load()
	raw, why = invoke(t.Context(), "posted")
	if len(raw) != 0 || !strings.Contains(why, "pending") || !strings.Contains(why, "may have been posted") || posts.Load() != before+1 {
		t.Fatalf("pending: %s %q posts=%d", raw, why, posts.Load()-before)
	}
	before = posts.Load()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	raw, why = invoke(ctx, "posted")
	if len(raw) != 0 || !strings.Contains(why, "unconfirmed") || !strings.Contains(why, "may have been posted") || posts.Load() != before+1 {
		t.Fatalf("cancelled: %s %q posts=%d", raw, why, posts.Load()-before)
	}
	if comments.Load() != 6 {
		t.Fatalf("fixture executed %d comments, want 6", comments.Load())
	}
}
