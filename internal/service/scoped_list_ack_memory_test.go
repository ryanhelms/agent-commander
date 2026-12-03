package service

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// These registered-route tests use only in-memory state and synthetic tokens.
// An acknowledgment identifies an applied filter; it is not authorization.
func TestScopedListAcknowledgmentMemory(t *testing.T) {
	const path = "/synthetic-checkout"
	run := func(id, project, checkout string) *Run {
		return &Run{ID: id, ProjectID: project, Path: checkout, Workers: []*Worker{{ID: "w-" + id}}}
	}
	s := newSectionTestService(nil,
		run("own", "p-one", path),
		run("same-project", "p-one", path),
		run("same-path-other-project", "p-two", path),
		run("other-path", "p-one", "/other-checkout"),
		run("legacy", "", path),
	)
	s.agentsState().Projects = []*Project{
		{ID: "p-one", WorkspaceID: "ws-one", Path: path},
		{ID: "p-two", WorkspaceID: "ws-other", Path: path},
	}
	stateOwner[workspacesState](&s.state).Personal = &LocalWorkspace{ID: "ws-one", Name: "Personal"}
	s.credentials.Tokens = map[string]string{digest("synthetic-worker-token"): "w-own"}
	mux := newRouteMux()
	s.registerAgentRoutes(mux, &operationRoutes{})

	get := func(path, token string) *httptest.ResponseRecorder {
		t.Helper()
		base, query, _ := strings.Cut(path, "?")
		r := httptest.NewRequest(http.MethodGet, base, nil)
		r.URL.RawQuery = query
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	check := func(path, token, list, field, value string, wantIDs []string) {
		t.Helper()
		w := get(path, token)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d, body %s", path, w.Code, w.Body.String())
		}
		var envelope map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		var rows []struct {
			ID          string `json:"id"`
			ProjectID   string `json:"project_id"`
			WorkspaceID string `json:"workspace_id"`
		}
		if err := json.Unmarshal(envelope[list], &rows); err != nil || rows == nil {
			t.Fatalf("%s is not an array: %s (%v)", list, w.Body.String(), err)
		}
		ids := make([]string, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
			if field == "project_id" && row.ProjectID != value || field == "workspace_id" && row.WorkspaceID != value {
				t.Fatalf("row is outside requested %s: %+v", field, row)
			}
		}
		if !reflect.DeepEqual(ids, wantIDs) {
			t.Fatalf("GET %s returned %v, want %v", path, ids, wantIDs)
		}
		raw, present := envelope["applied_filter"]
		if field == "" {
			if present {
				t.Fatalf("unfiltered GET %s included an acknowledgment", path)
			}
			return
		}
		var ack map[string]string
		if !present || json.Unmarshal(raw, &ack) != nil || !reflect.DeepEqual(ack, map[string]string{field: value}) {
			t.Fatalf("GET %s returned unexpected filter acknowledgment: %s", path, w.Body.String())
		}
	}

	t.Run("runs", func(t *testing.T) {
		check("/v1/runs", "", "runs", "", "", []string{"own", "same-project", "same-path-other-project", "other-path", "legacy"})
		check("/v1/runs?project_id=p-one", "", "runs", "project_id", "p-one", []string{"own", "same-project", "other-path"})
		check("/v1/runs?project_id=p-none", "", "runs", "project_id", "p-none", []string{})
		check("/v1/runs?project_id=p-one", "synthetic-worker-token", "runs", "project_id", "p-one", []string{"own", "same-project"})
		check("/v1/runs?project_id=p-two", "synthetic-worker-token", "runs", "project_id", "p-two", []string{})
		check("/v1/runs?project_id=p-none", "synthetic-worker-token", "runs", "project_id", "p-none", []string{})
		check("/v1/runs", "synthetic-worker-token", "runs", "", "", []string{"own", "same-project"})
		t.Run("inaccessible-and-absent-project-match", func(t *testing.T) {
			const selector = "/v1/runs?project_id=p-two"
			inaccessible := get(selector, "synthetic-worker-token")
			originalRuns, originalProjects := s.agentsState().Runs, s.agentsState().Projects
			defer func() {
				s.agentsState().Runs, s.agentsState().Projects = originalRuns, originalProjects
			}()
			var runs []*Run
			for _, candidate := range originalRuns {
				if candidate.ProjectID != "p-two" {
					runs = append(runs, candidate)
				}
			}
			var projects []*Project
			for _, candidate := range originalProjects {
				if candidate.ID != "p-two" {
					projects = append(projects, candidate)
				}
			}
			s.agentsState().Runs, s.agentsState().Projects = runs, projects
			absent := get(selector, "synthetic-worker-token")
			if inaccessible.Code != http.StatusOK || absent.Code != http.StatusOK || !bytes.Equal(inaccessible.Body.Bytes(), absent.Body.Bytes()) {
				t.Fatalf("same selector revealed project presence: inaccessible=%d %s absent=%d %s", inaccessible.Code, inaccessible.Body.String(), absent.Code, absent.Body.String())
			}
		})
		for _, path := range []string{"/v1/runs?project_id=", "/v1/runs?project_id=p-one&project_id=p-two", "/v1/runs?project_id=p-one;bad", "/v1/runs?other=%zz"} {
			if w := get(path, ""); w.Code != http.StatusBadRequest {
				t.Errorf("GET %s: status %d, want 400", path, w.Code)
			}
		}
	})

	t.Run("projects", func(t *testing.T) {
		check("/v1/projects", "", "projects", "", "", []string{"p-one", "p-two"})
		check("/v1/projects?workspace_id=ws-one", "", "projects", "workspace_id", "ws-one", []string{"p-one"})
		s.agentsState().Projects = nil
		check("/v1/projects?workspace_id=ws-one", "", "projects", "workspace_id", "ws-one", []string{})
		if w := get("/v1/projects?workspace_id=ws-unknown", ""); w.Code != http.StatusNotFound {
			t.Errorf("unknown workspace: status %d, want 404", w.Code)
		}
		for _, path := range []string{"/v1/projects?workspace_id=", "/v1/projects?workspace_id=ws-one&workspace_id=ws-other", "/v1/projects?workspace_id=ws-one;bad", "/v1/projects?other=%zz"} {
			if w := get(path, ""); w.Code != http.StatusBadRequest {
				t.Errorf("GET %s: status %d, want 400", path, w.Code)
			}
		}
		if w := get("/v1/projects?workspace_id=ws-one", "synthetic-worker-token"); w.Code != http.StatusForbidden {
			t.Errorf("worker project listing: status %d, want 403", w.Code)
		}
	})
}
