package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestDirectoryProjects(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(f.dir, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	parseProject := func(body []byte) Project {
		t.Helper()
		var p Project
		if err := json.Unmarshal(body, &p); err != nil || p.ID == "" {
			t.Fatalf("invalid project %s: %v", body, err)
		}
		return p
	}
	open := func(path string, code int) Project {
		t.Helper()
		return parseProject(f.call("POST", "/v1/projects", "", map[string]string{"path": path}, code, ""))
	}
	p := open(dir, http.StatusCreated)
	runList := f.call("GET", "/v1/runs", "", nil, http.StatusOK, "")
	if string(runList) != "{\"runs\":[]}\n" {
		t.Fatalf("opening a folder should leave the run list empty: %s", runList)
	}
	if got := open(alias, http.StatusOK); got != p || p.Path != canonical {
		t.Fatalf("opening the same directory twice returned %+v and %+v", p, got)
	}
	neighbor := filepath.Join(t.TempDir(), filepath.Base(dir))
	if err := os.Mkdir(neighbor, 0700); err != nil {
		t.Fatal(err)
	}
	if got := open(neighbor, http.StatusCreated); got.ID == p.ID || got.Name != p.Name {
		t.Fatalf("distinct directory with the same basename returned %+v", got)
	}
	f.call("POST", "/v1/projects", "", map[string]string{"path": "relative"}, http.StatusBadRequest, "")

	payload := map[string]string{"project_id": p.ID, "task": "Plan from the saved folder"}
	created := f.call("POST", "/v1/runs", "", payload, http.StatusCreated, "project-launch")
	first := f.launched()
	if first.Path != canonical {
		t.Fatalf("coordinator launched in %q, want %q", first.Path, canonical)
	}
	retried := f.call("POST", "/v1/runs", "", payload, http.StatusOK, "project-launch")
	if string(created) != string(retried) {
		t.Fatalf("retry changed the run: %s and %s", created, retried)
	}
	f.call("POST", "/v1/runs", "", map[string]string{
		"project_id": p.ID, "path": neighbor, "task": "Mismatched project",
	}, http.StatusConflict, "")
	legacyPath := f.call("POST", "/v1/runs", "", map[string]string{
		"path": alias, "task": "Plan from the caller's directory",
	}, http.StatusCreated, "")
	second := f.launched()
	if second.Path != alias || second.RunID == first.RunID {
		t.Fatalf("path-based launch lost the caller's directory or run identity: %+v", second)
	}
	for _, body := range [][]byte{created, legacyPath} {
		var run Run
		if err := json.Unmarshal(body, &run); err != nil || run.ProjectID != p.ID {
			t.Fatalf("run was not associated with project %s: %s (%v)", p.ID, body, err)
		}
	}
	f.call("GET", "/v1/projects", first.Token, nil, http.StatusForbidden, "")
	f.call("POST", "/v1/projects", first.Token, map[string]string{"path": dir}, http.StatusForbidden, "")
	f.call("GET", "/v1/runs/"+second.RunID, first.Token, nil, http.StatusForbidden, "")

	f.api, err = New(f.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := open(dir, http.StatusOK); got != p {
		t.Fatalf("project changed after restart: %+v, want %+v", got, p)
	}
}

func TestRunProjectDisplayName(t *testing.T) {
	stateDir := t.TempDir()
	checkout, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := legacyDatabase{Projects: []*Project{{ID: "p-named", Name: "Named project", Path: checkout}}}
	if err := writeStateJSON(filepath.Join(stateDir, "state.json"), old); err != nil {
		t.Fatal(err)
	}
	api, err := New(stateDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{t: t, api: api}
	for _, tc := range []struct {
		name  string
		input map[string]string
		want  string
	}{
		{"registered project", map[string]string{"project_id": "p-named", "task": "Plan"}, "Named project"},
		{"explicit label", map[string]string{"project_id": "p-named", "project": "Custom run label", "task": "Plan"}, "Custom run label"},
		{"legacy path", map[string]string{"path": checkout, "task": "Plan"}, filepath.Base(checkout)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var run Run
			body := f.call("POST", "/v1/runs", "", tc.input, http.StatusCreated, "")
			if err := json.Unmarshal(body, &run); err != nil || run.Project != tc.want || run.ProjectID != "p-named" {
				t.Fatalf("unexpected run: %s (%v); want project name %q", body, err, tc.want)
			}
		})
	}
}

func TestDirectoryProjectsRecoverLegacyHistory(t *testing.T) {
	stateDir := t.TempDir()
	missingPath := filepath.Join(stateDir, "unavailable")
	old := legacyDatabase{Runs: []*Run{
		{ID: "r-old-1", Path: missingPath, Project: "Historical project", Status: "stopped"},
		{ID: "r-old-2", Path: missingPath, Project: "Historical project", Status: "stopped"},
	}}
	statePath := filepath.Join(stateDir, "state.json")
	if err := writeStateJSON(statePath, old); err != nil {
		t.Fatal(err)
	}
	api, err := New(stateDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var migrated legacyDatabase
	if err := json.Unmarshal(data, &migrated); err != nil {
		t.Fatal(err)
	}
	if len(migrated.Projects) != 1 || migrated.Projects[0].Path != missingPath {
		t.Fatalf("expected one project at the saved path, got %+v", migrated.Projects)
	}
	p := migrated.Projects[0]
	for _, r := range migrated.Runs {
		if r.ProjectID == "" || r.ProjectID != p.ID {
			t.Fatalf("legacy run %s was not migrated to %s", r.ID, p.ID)
		}
	}
	f := fixture{t: t, api: api}
	f.call("POST", "/v1/runs", "", map[string]string{"project_id": p.ID, "task": "Plan"}, http.StatusBadRequest, "")
}

func TestLegacyProjectsKeepIdentityInPersonalWorkspace(t *testing.T) {
	stateDir := t.TempDir()
	checkout := t.TempDir()
	statePath := filepath.Join(stateDir, "state.json")
	old := legacyDatabase{Projects: []*Project{{ID: "p-existing", Name: "Existing", Path: checkout}}, Runs: []*Run{}}
	if err := writeStateJSON(statePath, old); err != nil {
		t.Fatal(err)
	}
	var workspaceID string
	for range 2 {
		api, err := New(stateDir, nil)
		if err != nil {
			t.Fatal(err)
		}
		f := fixture{t: t, api: api}
		var response struct {
			Workspaces []LocalWorkspace `json:"workspaces"`
		}
		body := f.call("GET", "/v1/workspaces", "", nil, http.StatusOK, "")
		if err := json.Unmarshal(body, &response); err != nil || len(response.Workspaces) != 1 {
			t.Fatalf("invalid workspaces %s: %v", body, err)
		}
		if response.Workspaces[0].ID == "" {
			t.Fatal("personal workspace has no stable ID")
		}
		if workspaceID == "" {
			workspaceID = response.Workspaces[0].ID
		}
		if response.Workspaces[0].ID != workspaceID {
			t.Fatal("workspace identity changed on restart")
		}
		var projects struct {
			Projects []Project `json:"projects"`
		}
		body = f.call("GET", "/v1/projects", "", nil, http.StatusOK, "")
		if err := json.Unmarshal(body, &projects); err != nil || len(projects.Projects) != 1 || projects.Projects[0].ID != "p-existing" || projects.Projects[0].WorkspaceID != workspaceID {
			t.Fatalf("project identity or workspace changed: %s (%v)", body, err)
		}
		filtered := f.call("GET", "/v1/projects?workspace_id="+url.QueryEscape(workspaceID), "", nil, http.StatusOK, "")
		var selection struct {
			Projects      []Project         `json:"projects"`
			AppliedFilter map[string]string `json:"applied_filter"`
		}
		if err := json.Unmarshal(filtered, &selection); err != nil || !reflect.DeepEqual(selection.Projects, projects.Projects) || !reflect.DeepEqual(selection.AppliedFilter, map[string]string{"workspace_id": workspaceID}) {
			t.Fatalf("filtered legacy project changed across restart: %s, want %s (%v)", filtered, body, err)
		}
		f.call("GET", "/v1/workspaces", "invalid-token", nil, http.StatusForbidden, "")
	}
	if _, err := os.Stat(filepath.Join(checkout, ".agent-commander")); !os.IsNotExist(err) {
		t.Fatalf("migration wrote to checkout: %v", err)
	}
}

func TestProjectsWorkspaceFilter(t *testing.T) {
	f := newFixture(t)
	var workspace struct {
		Workspaces []LocalWorkspace `json:"workspaces"`
	}
	if err := json.Unmarshal(f.call("GET", "/v1/workspaces", "", nil, http.StatusOK, ""), &workspace); err != nil || len(workspace.Workspaces) != 1 {
		t.Fatalf("workspace list: %+v (%v)", workspace, err)
	}
	id := url.QueryEscape(workspace.Workspaces[0].ID)
	var empty struct {
		Projects      []Project         `json:"projects"`
		AppliedFilter map[string]string `json:"applied_filter"`
	}
	if got := f.call("GET", "/v1/projects?workspace_id="+id, "", nil, http.StatusOK, ""); json.Unmarshal(got, &empty) != nil || empty.Projects == nil || len(empty.Projects) != 0 || !reflect.DeepEqual(empty.AppliedFilter, map[string]string{"workspace_id": workspace.Workspaces[0].ID}) {
		t.Fatalf("empty workspace: %s", got)
	}
	f.call("POST", "/v1/projects", "", map[string]string{"path": t.TempDir()}, http.StatusCreated, "")
	all := f.call("GET", "/v1/projects", "", nil, http.StatusOK, "")
	filtered := f.call("GET", "/v1/projects?workspace_id="+id, "", nil, http.StatusOK, "")
	var allResult struct {
		Projects []Project `json:"projects"`
	}
	var filteredResult struct {
		Projects      []Project         `json:"projects"`
		AppliedFilter map[string]string `json:"applied_filter"`
	}
	if err := json.Unmarshal(all, &allResult); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(filtered, &filteredResult); err != nil || !reflect.DeepEqual(allResult.Projects, filteredResult.Projects) || !reflect.DeepEqual(filteredResult.AppliedFilter, map[string]string{"workspace_id": workspace.Workspaces[0].ID}) {
		t.Fatalf("workspace projects %s, want %s", filtered, all)
	}
	f.call("GET", "/v1/projects?workspace_id=missing", "", nil, http.StatusNotFound, "")
	f.call("GET", "/v1/projects?workspace_id=", "", nil, http.StatusBadRequest, "")
	f.call("GET", "/v1/projects?workspace_id="+id+"&workspace_id="+id, "", nil, http.StatusBadRequest, "")
	f.call("GET", "/v1/projects?workspace_id=other;ignored&workspace_id="+id, "", nil, http.StatusBadRequest, "")
	f.call("GET", "/v1/projects?unrelated=bad;value", "", nil, http.StatusBadRequest, "")
	worker := f.run()
	f.call("GET", "/v1/projects?workspace_id="+id, worker.Token, nil, http.StatusForbidden, "")
	r := httptest.NewRequest("GET", "/v1/projects?workspace_id="+id, nil)
	r.Header.Set(deviceHeader, "peer")
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("device request returned %d", w.Code)
	}
	if !slices.ContainsFunc(Routes(f.api), func(r Route) bool {
		return r.Pattern == "GET /v1/projects" && slices.Equal(r.Classes, []AuthClass{ClassOwner}) && !r.Hosted
	}) {
		t.Fatal("project list must remain owner-only and unavailable to hosted clients")
	}
}

func TestProjectsWorkspaceFilterExcludesOtherAssociations(t *testing.T) {
	s := newSectionTestService(nil)
	id := s.ensurePersonalWorkspace().ID
	s.agentsState().Projects = []*Project{
		{ID: "p-matching", WorkspaceID: id},
		{ID: "p-other", WorkspaceID: "another-workspace"},
	}
	result, err := s.listProjects(httptest.NewRequest("GET", "/v1/projects?workspace_id="+url.QueryEscape(id), nil), "")
	if err != nil {
		t.Fatal(err)
	}
	body, ok := result.body.(map[string]any)
	if !ok {
		t.Fatalf("unexpected filtered project response: %#v", result.body)
	}
	projects, ok := body["projects"].([]*Project)
	if !ok || !reflect.DeepEqual(body["applied_filter"], map[string]string{"workspace_id": id}) {
		t.Fatalf("missing workspace filter acknowledgment: %#v", body)
	}
	if len(projects) != 1 || projects[0].ID != "p-matching" {
		t.Fatalf("unexpected filtered projects: %+v", projects)
	}
}

func TestPersonalWorkspaceExistsBeforeOpeningProject(t *testing.T) {
	f := newFixture(t)
	var first struct {
		Workspaces []LocalWorkspace `json:"workspaces"`
	}
	if err := json.Unmarshal(f.call("GET", "/v1/workspaces", "", nil, http.StatusOK, ""), &first); err != nil || len(first.Workspaces) != 1 || first.Workspaces[0].ID == "" {
		t.Fatalf("expected a personal workspace on first start: %+v (%v)", first, err)
	}
	api, err := New(f.dir, f.p)
	if err != nil {
		t.Fatal(err)
	}
	f.api = api
	var restarted struct {
		Workspaces []LocalWorkspace `json:"workspaces"`
	}
	if err := json.Unmarshal(f.call("GET", "/v1/workspaces", "", nil, http.StatusOK, ""), &restarted); err != nil || len(restarted.Workspaces) != 1 || restarted.Workspaces[0].ID != first.Workspaces[0].ID {
		t.Fatalf("workspace identity changed on restart: %+v (%v)", restarted, err)
	}
}
