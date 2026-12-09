package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// This exercises createRun with synthetic preparation and in-memory state. It
// does not execute launch verification, persistence, or the HTTP route.
func TestCreateRunRetainsSelectedProjectWithDuplicatePaths(t *testing.T) {
	const shared = "/synthetic-shared-checkout"
	s := newSectionTestService(nil)
	s.agentsState().Projects = []*Project{
		{ID: "p-first", Name: "First", Path: shared},
		{ID: "p-selected", Name: "Selected", Path: shared},
	}
	request := func(body string, prepared *launchPreparation, key string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/v1/runs", nil)
		ctx := context.WithValue(r.Context(), bodyKey{}, []byte(body))
		if prepared != nil {
			ctx = context.WithValue(ctx, launchCheckKey{}, *prepared)
		}
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		return r.WithContext(ctx)
	}
	prepare := func(path, projectPath string) *launchPreparation {
		return &launchPreparation{input: launchPrerequisites{client: "claude", path: path}, projectPath: projectPath}
	}

	const selectedBody = `{"project_id":"p-selected","task":"Plan"}`
	accepted, err := s.createRun(request(selectedBody, prepare(shared, shared), "selection-retry"), "")
	if err != nil || accepted.code != http.StatusCreated || !accepted.mutated {
		t.Fatalf("selection failed: code %d, error %v", accepted.code, err)
	}
	run, ok := accepted.body.(*Run)
	if !ok || run.ProjectID != "p-selected" || run.Project != "Selected" || run.Path != shared {
		t.Fatalf("run did not retain the selected project: %+v", accepted.body)
	}
	if len(s.agentsState().Runs) != 1 || len(s.credentials.Tokens) != 1 {
		t.Fatal("unexpected initial in-memory state")
	}

	// Replays return the recorded run before launch preparation is consulted.
	replayed, err := s.createRun(request(selectedBody, nil, "selection-retry"), "")
	if err != nil || replayed.code != http.StatusOK || replayed.mutated || replayed.body != run ||
		len(s.agentsState().Runs) != 1 || len(s.credentials.Tokens) != 1 {
		t.Fatalf("replay changed the result or state: %+v, error %v", replayed, err)
	}

	const other = "/synthetic-other-checkout"
	mismatchBody := `{"project_id":"p-selected","path":"` + other + `","task":"Plan"}`
	_, err = s.createRun(request(mismatchBody, prepare(other, other), ""), "")
	var apiErr *apiError
	if !errors.As(err, &apiErr) || apiErr.code != http.StatusConflict || len(s.agentsState().Runs) != 1 {
		t.Fatalf("path mismatch was not refused without a run: %v", err)
	}

	pathBody := `{"path":"` + shared + `","task":"Plan"}`
	pathResult, err := s.createRun(request(pathBody, prepare(shared, shared), ""), "")
	pathRun, ok := pathResult.body.(*Run)
	if err != nil || !ok || pathRun.ProjectID != "p-first" || pathRun.Project != "synthetic-shared-checkout" {
		t.Fatalf("legacy path selection changed: %+v, error %v", pathResult.body, err)
	}
}
