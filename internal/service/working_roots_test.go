package service

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkingRootsInheritPerHostAndSurviveRestart(t *testing.T) {
	f := newFixture(t)
	var project Project
	if err := json.Unmarshal(f.call("POST", "/v1/projects", "", map[string]string{"path": t.TempDir()}, http.StatusCreated, ""), &project); err != nil {
		t.Fatal(err)
	}
	workspacePath := "/v1/workspaces/" + project.WorkspaceID + "/roots/"
	projectPath := "/v1/projects/" + project.ID + "/roots/"
	read := func(path string) workingRoot {
		t.Helper()
		var root workingRoot
		if err := json.Unmarshal(f.call("GET", path, "", nil, http.StatusOK, ""), &root); err != nil {
			t.Fatal(err)
		}
		return root
	}
	write := func(path, root string, status int) {
		t.Helper()
		f.call("POST", path, "", map[string]string{"root": root}, status, "")
	}
	if got := read(projectPath + "mac"); got.Source != "inherited" || got.Resolved {
		t.Fatalf("unset project root: %+v", got)
	}
	write(workspacePath+"mac", "/Users/example/projects/../work", http.StatusOK)
	write(workspacePath+"linux", "/srv/work", http.StatusOK)
	if got := read(projectPath + "mac"); got.Source != "inherited" || got.ResolvedRoot != "/Users/example/work" || !got.Resolved {
		t.Fatalf("inherited root: %+v", got)
	}
	write(projectPath+"mac", "app/../project", http.StatusOK)
	write(projectPath+"linux", "/opt/project", http.StatusOK)
	if got := read(projectPath + "mac"); got.Source != "overridden" || got.ConfiguredRoot != "project" || got.ResolvedRoot != "/Users/example/work/project" {
		t.Fatalf("relative override: %+v", got)
	}
	if got := read(projectPath + "linux"); got.Source != "overridden" || got.ResolvedRoot != "/opt/project" {
		t.Fatalf("absolute override: %+v", got)
	}
	write(projectPath+"other", "nested", http.StatusOK)
	if got := read(projectPath + "other"); got.Source != "overridden" || got.Resolved || got.ResolvedRoot != "" {
		t.Fatalf("relative root without workspace root: %+v", got)
	}
	for _, path := range []string{"../outside", "nested/../../outside"} {
		write(projectPath+"mac", path, http.StatusBadRequest)
	}
	write(workspacePath+"mac", "relative", http.StatusBadRequest)
	f.call("POST", projectPath+"mac", "", map[string]string{}, http.StatusBadRequest, "")
	if got := read(projectPath + "mac"); got.ResolvedRoot != "/Users/example/work/project" {
		t.Fatalf("rejected write changed root: %+v", got)
	}
	worker := f.run()
	f.call("GET", projectPath+"mac", worker.Token, nil, http.StatusForbidden, "")
	f.call("POST", workspacePath+"mac", worker.Token, map[string]string{"root": "/tmp/other"}, http.StatusForbidden, "")
	var err error
	f.api, err = New(f.dir, f.p)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(projectPath + "mac"); got.ResolvedRoot != "/Users/example/work/project" || got.Source != "overridden" {
		t.Fatalf("restart changed root: %+v", got)
	}
	if got := read(projectPath + "linux"); got.ResolvedRoot != "/opt/project" {
		t.Fatalf("restart changed other host: %+v", got)
	}
	write(projectPath+"mac", "", http.StatusOK)
	if got := read(projectPath + "mac"); got.Source != "inherited" || got.ResolvedRoot != "/Users/example/work" {
		t.Fatalf("cleared override: %+v", got)
	}
	write(workspacePath+"mac", "", http.StatusOK)
	if got := read(projectPath + "mac"); got.Source != "inherited" || got.Resolved {
		t.Fatalf("cleared workspace root: %+v", got)
	}
}

func TestWorkingRootPersistenceFailureRollsBack(t *testing.T) {
	f := newFixture(t)
	var project Project
	if err := json.Unmarshal(f.call("POST", "/v1/projects", "", map[string]string{"path": t.TempDir()}, http.StatusCreated, ""), &project); err != nil {
		t.Fatal(err)
	}
	path := "/v1/workspaces/" + project.WorkspaceID + "/roots/mac"
	f.call("POST", path, "", map[string]string{"root": "/old"}, http.StatusOK, "")
	sectionPath := filepath.Join(f.dir, "plugin-state", "commander.workspaces", workspaceSectionID+".json")
	if err := os.Rename(sectionPath, sectionPath+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sectionPath, 0700); err != nil {
		t.Fatal(err)
	}
	f.call("POST", path, "", map[string]string{"root": "/new"}, http.StatusInternalServerError, "")
	var root workingRoot
	if err := json.Unmarshal(f.call("GET", path, "", nil, http.StatusOK, ""), &root); err != nil {
		t.Fatal(err)
	}
	if root.ResolvedRoot != "/old" {
		t.Fatalf("failed write left root %+v", root)
	}
	if err := os.Remove(sectionPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(sectionPath+".saved", sectionPath); err != nil {
		t.Fatal(err)
	}
	var err error
	f.api, err = New(f.dir, f.p)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(f.call("GET", path, "", nil, http.StatusOK, ""), &root); err != nil || root.ResolvedRoot != "/old" {
		t.Fatalf("restart after failed write returned %+v: %v", root, err)
	}
}

func TestWorkspaceRootsSurviveOlderStateWriter(t *testing.T) {
	f := newFixture(t)
	worker := f.run()
	var projects struct {
		Projects []Project `json:"projects"`
	}
	if err := json.Unmarshal(f.call("GET", "/v1/projects", "", nil, http.StatusOK, ""), &projects); err != nil || len(projects.Projects) != 1 {
		t.Fatalf("projects %+v: %v", projects, err)
	}
	project := projects.Projects[0]
	workspacePath := "/v1/workspaces/" + project.WorkspaceID + "/roots/mac"
	projectPath := "/v1/projects/" + project.ID + "/roots/mac"
	f.call("POST", workspacePath, "", map[string]string{"root": "/work"}, http.StatusOK, "")
	f.call("POST", projectPath, "", map[string]string{"root": "app"}, http.StatusOK, "")

	// An older build reads and rewrites state.json without the new fields.
	statePath := filepath.Join(f.dir, "state.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var old map[string]json.RawMessage
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	delete(old, "personal_workspace")
	delete(old, "workspace_roots")
	delete(old, "project_roots")
	var oldProjects []map[string]any
	if err := json.Unmarshal(old["projects"], &oldProjects); err != nil {
		t.Fatal(err)
	}
	delete(oldProjects[0], "workspace_id")
	secondPath := t.TempDir()
	oldProjects = append(oldProjects, map[string]any{"id": "p-from-old-build", "name": "Other", "path": secondPath})
	old["projects"], err = json.Marshal(oldProjects)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeStateJSON(statePath, old); err != nil {
		t.Fatal(err)
	}
	f.api, err = New(f.dir, f.p)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(f.call("GET", "/v1/projects", "", nil, http.StatusOK, ""), &projects); err != nil || len(projects.Projects) != 2 {
		t.Fatalf("recovered projects %+v: %v", projects, err)
	}
	if projects.Projects[0].ID != project.ID || projects.Projects[0].Path != project.Path || projects.Projects[0].WorkspaceID != project.WorkspaceID ||
		projects.Projects[1].ID != "p-from-old-build" || projects.Projects[1].WorkspaceID != project.WorkspaceID {
		t.Fatalf("older projects changed: %+v", projects.Projects)
	}
	var root workingRoot
	if err := json.Unmarshal(f.call("GET", projectPath, "", nil, http.StatusOK, ""), &root); err != nil || root.ResolvedRoot != "/work/app" {
		t.Fatalf("lost roots %+v: %v", root, err)
	}
	var run Run
	if err := json.Unmarshal(f.call("GET", "/v1/runs/"+worker.RunID, "", nil, http.StatusOK, ""), &run); err != nil || run.ID != worker.RunID || run.ProjectID != project.ID || run.Path != worker.Path {
		t.Fatalf("lost run identity %+v: %v", run, err)
	}
}

func TestWorkspaceSectionSurvivesInterruptedCoreMigration(t *testing.T) {
	dir := t.TempDir()
	sectionPath := filepath.Join(dir, "plugin-state", "commander.workspaces", workspaceSectionID+".json")
	if err := os.MkdirAll(filepath.Dir(sectionPath), 0700); err != nil {
		t.Fatal(err)
	}
	section := map[string]any{"format": 1, "plugin": "commander.workspaces", "section": workspaceSectionID, "version": 1,
		"value": map[string]any{"personal_workspace": map[string]string{"id": "ws-before-crash", "name": "Personal"}, "workspace_roots": map[string]any{"ws-before-crash": map[string]string{"mac": "/work"}}}}
	if err := writeStateJSON(sectionPath, section); err != nil {
		t.Fatal(err)
	}
	checkout := t.TempDir()
	if err := writeStateJSON(filepath.Join(dir, "state.json"), legacyDatabase{Projects: []*Project{{ID: "p-before-crash", Name: "Old", Path: checkout}}, Runs: []*Run{}}); err != nil {
		t.Fatal(err)
	}
	api, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{t: t, api: api, dir: dir}
	var projects struct {
		Projects []Project `json:"projects"`
	}
	if err := json.Unmarshal(f.call("GET", "/v1/projects", "", nil, http.StatusOK, ""), &projects); err != nil || len(projects.Projects) != 1 || projects.Projects[0].WorkspaceID != "ws-before-crash" {
		t.Fatalf("interrupted migration %+v: %v", projects, err)
	}
	var root workingRoot
	if err := json.Unmarshal(f.call("GET", "/v1/projects/p-before-crash/roots/mac", "", nil, http.StatusOK, ""), &root); err != nil || root.ResolvedRoot != "/work" {
		t.Fatalf("lost committed section %+v: %v", root, err)
	}
}

func TestWorkspaceSectionImportsPrototypeState(t *testing.T) {
	dir := t.TempDir()
	checkout := t.TempDir()
	prototype := map[string]any{
		"projects":           []Project{{ID: "p-prototype", Name: "Old", Path: checkout, WorkspaceID: "ws-prototype"}},
		"runs":               []Run{},
		"personal_workspace": LocalWorkspace{ID: "ws-prototype", Name: "Personal"},
		"workspace_roots":    map[string]map[string]string{"ws-prototype": {"mac": "/prior"}},
		"project_roots":      map[string]map[string]string{"p-prototype": {"mac": "app"}},
	}
	if err := writeStateJSON(filepath.Join(dir, "state.json"), prototype); err != nil {
		t.Fatal(err)
	}
	api, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{t: t, api: api, dir: dir}
	var root workingRoot
	if err := json.Unmarshal(f.call("GET", "/v1/projects/p-prototype/roots/mac", "", nil, http.StatusOK, ""), &root); err != nil || root.ResolvedRoot != "/prior/app" {
		t.Fatalf("prototype root %+v: %v", root, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugin-state", "commander.workspaces", workspaceSectionID+".json")); err != nil {
		t.Fatalf("prototype was not imported: %v", err)
	}
}

func TestWorkingRootDoesNotDependOnCoreStateWrite(t *testing.T) {
	f := newFixture(t)
	var project Project
	if err := json.Unmarshal(f.call("POST", "/v1/projects", "", map[string]string{"path": t.TempDir()}, http.StatusCreated, ""), &project); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(f.dir, "state.json")
	if err := os.Rename(statePath, statePath+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(statePath, 0700); err != nil {
		t.Fatal(err)
	}
	path := "/v1/workspaces/" + project.WorkspaceID + "/roots/mac"
	f.call("POST", path, "", map[string]string{"root": "/committed"}, http.StatusOK, "")
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(statePath+".saved", statePath); err != nil {
		t.Fatal(err)
	}
	var err error
	f.api, err = New(f.dir, f.p)
	if err != nil {
		t.Fatal(err)
	}
	var root workingRoot
	if err := json.Unmarshal(f.call("GET", path, "", nil, http.StatusOK, ""), &root); err != nil || root.ResolvedRoot != "/committed" {
		t.Fatalf("section write did not survive %+v: %v", root, err)
	}
}
