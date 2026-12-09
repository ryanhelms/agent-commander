package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// This exercises a synthetically seeded receipt through the registered route.
// The identical payload is asserted by the CLI parser test in another package;
// there is no shared transport, persistence, or real launch in this fixture.
func TestProjectRunRegisteredRouteMemoryReplay(t *testing.T) {
	const path = "/synthetic-shared-checkout"
	const body = `{"client":"claude","project_id":"p-selected","task":"Plan"}`
	const key = "synthetic-replay"
	s := newSectionTestService(nil)
	// Unexpected persistence fails because /dev/null is not a directory.
	s.path = "/dev/null/state.json"
	s.agentsState().Projects = []*Project{
		{ID: "p-first", Name: "First", Path: path},
		{ID: "p-selected", Name: "Selected", Path: path},
	}
	seed := httptest.NewRequest(http.MethodPost, "/v1/runs", nil)
	seed.Header.Set("Idempotency-Key", key)
	ctx := context.WithValue(seed.Context(), bodyKey{}, []byte(body))
	ctx = context.WithValue(ctx, launchCheckKey{}, launchPreparation{
		input: launchPrerequisites{client: "claude", path: path}, projectPath: path,
	})
	created, err := s.createRun(seed.WithContext(ctx), "")
	if err != nil || !created.mutated {
		t.Fatalf("could not seed in-memory receipt: %v", err)
	}
	initial, ok := created.body.(*Run)
	if !ok || initial.ProjectID != "p-selected" || initial.Project != "Selected" {
		t.Fatalf("unexpected selected run: %+v", created.body)
	}
	before, err := json.Marshal(s.state.document(false))
	if err != nil {
		t.Fatal(err)
	}
	mux := newRouteMux()
	s.registerAgentRoutes(mux, &operationRoutes{})
	post := func(payload, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/runs", strings.NewReader(payload))
		r.Header.Set("Idempotency-Key", key)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, r)
		return response
	}
	response := post(body, "")
	var replay Run
	if err := json.Unmarshal(response.Body.Bytes(), &replay); response.Code != http.StatusOK || err != nil ||
		replay.ID != initial.ID || replay.ProjectID != "p-selected" || replay.Project != "Selected" {
		t.Fatalf("unexpected owner replay: status %d, error %v", response.Code, err)
	}
	if response := post(body, "synthetic-worker"); response.Code != http.StatusForbidden {
		t.Fatalf("worker was not refused before the owner route: %d", response.Code)
	}
	if response := post(`{"client":"claude","project_id":"p-selected","task":"Changed"}`, ""); response.Code != http.StatusConflict {
		t.Fatalf("changed intent did not conflict: %d", response.Code)
	}
	after, err := json.Marshal(s.state.document(false))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("replays or refusals changed in-memory state: %v", err)
	}
}
