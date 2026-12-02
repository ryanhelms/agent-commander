package service

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// This test exercises admission and receipt recovery without running the
// asynchronous integration callback or changing a checkout.
func TestIntegrationAdmissionRequiresLiveCoordinator(t *testing.T) {
	coordinator := &Worker{ID: "w-coordinator", Role: "coordinator", State: "working"}
	other := &Worker{ID: "w-other", Role: "worker", State: "working"}
	run := &Run{ID: "r-test", CoordinatorID: coordinator.ID, Status: "running", WorkerLimit: 4,
		Workers: []*Worker{coordinator, other}, Integrations: []*Integration{{ID: "i-existing"}}}
	s := newSectionTestService(nil, run)
	s.credentials.Tokens[digest("coordinator-token")] = coordinator.ID
	s.credentials.Tokens[digest("other-token")] = other.ID
	path := "/v1/runs/" + run.ID + "/integrations"
	input := struct {
		Workers []string `json:"worker_ids"`
	}{Workers: []string{"w-handoff"}}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	intent := digest(string(body))
	for _, actor := range []string{"", coordinator.ID} {
		s.credentials.Receipts[receiptKey(actor, path, "existing-key")] = retryReceipt{Intent: intent, Target: "i-existing"}
	}
	mux := newRouteMux()
	mux.handle("POST /v1/runs/{run}/integrations", ownerOrWorker(WorkerCoordinator), s.handle(s.beginIntegration))
	call := func(token, key string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Idempotency-Key", key)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, req)
		if response.Code != want {
			t.Fatalf("integration admission got %d, want %d: %s", response.Code, want, response.Body.String())
		}
		if want == http.StatusOK {
			var got Integration
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || got.ID != "i-existing" {
				t.Fatalf("receipt changed: %+v (%v)", got, err)
			}
		}
	}
	call("coordinator-token", "existing-key", http.StatusOK)
	call("coordinator-token", "new-key", http.StatusConflict) // Invalid handoff reaches normal validation.
	call("other-token", "existing-key", http.StatusForbidden)
	for _, state := range []string{"stopping", "stopped"} {
		coordinator.State = state
		call("coordinator-token", "new-key", http.StatusForbidden)
		call("coordinator-token", "existing-key", http.StatusForbidden)
		coordinator.State = "working"
		run.Status = state
		call("coordinator-token", "new-key", http.StatusForbidden)
		call("coordinator-token", "existing-key", http.StatusForbidden)
		// An owner may still inspect the existing historical receipt.
		call("", "existing-key", http.StatusOK)
		call("", "new-key", http.StatusConflict) // Owner reaches normal handoff validation.
		run.Status = "running"
	}
	// Denial leaves the original receipt intact for an authorized caller.
	call("coordinator-token", "existing-key", http.StatusOK)
}
