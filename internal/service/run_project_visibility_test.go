package service

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkerRunReadsStayWithinProjectAndPath(t *testing.T) {
	state := t.TempDir()
	checkout := t.TempDir()
	canonical, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(state, "checkout-alias")
	if err := os.Symlink(canonical, alias); err != nil {
		t.Fatal(err)
	}

	makeRun := func(id, project, path string) *Run {
		worker := &Worker{ID: "w-" + id, RunID: id, Role: "coordinator", State: "completed", Host: "localhost", Worktree: path}
		return &Run{ID: id, ProjectID: project, Path: path, Status: "stopped", CoordinatorID: worker.ID,
			Workers: []*Worker{worker}, Requests: []*Question{{ID: "q-" + id, WorkerID: worker.ID, Question: "Question", Status: "pending"}}}
	}
	runs := []*Run{
		makeRun("first", "p-one", canonical),
		makeRun("other-project", "p-two", canonical),
		makeRun("same-project", "p-one", canonical),
		makeRun("alias", "p-one", alias),
		makeRun("legacy-one", "", "unresolved-legacy"),
		makeRun("legacy-two", "", "unresolved-legacy"),
		makeRun("known-legacy-path", "p-one", "unresolved-legacy"),
	}
	database := legacyDatabase{Projects: []*Project{{ID: "p-one", Path: canonical, Name: "One"}, {ID: "p-two", Path: canonical, Name: "Two"}},
		Runs: runs, Tokens: map[string]string{}}
	for _, run := range runs {
		database.Tokens[digest("token-"+run.ID)] = run.CoordinatorID
	}
	if err := writeStateJSON(filepath.Join(state, "state.json"), database); err != nil {
		t.Fatal(err)
	}
	api, err := New(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{t: t, api: api, dir: state}
	token := "token-first"
	f.call("GET", "/v1/runs/first", token, nil, http.StatusOK, "")
	f.call("GET", "/v1/runs/same-project", token, nil, http.StatusOK, "")
	f.call("GET", "/v1/runs/other-project", token, nil, http.StatusForbidden, "")
	f.call("GET", "/v1/runs/alias", token, nil, http.StatusForbidden, "")
	f.call("GET", "/v1/runs/other-project", "", nil, http.StatusOK, "")

	var result struct {
		Runs          []Run             `json:"runs"`
		AppliedFilter map[string]string `json:"applied_filter"`
	}
	if err := json.Unmarshal(f.call("GET", "/v1/runs", token, nil, http.StatusOK, ""), &result); err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, run := range result.Runs {
		seen[run.ID] = true
	}
	if len(seen) != 2 || !seen["first"] || !seen["same-project"] {
		t.Fatalf("unexpected visible runs: %+v", seen)
	}
	filtered := f.call("GET", "/v1/runs?project_id=p-one", token, nil, http.StatusOK, "")
	if err := json.Unmarshal(filtered, &result); err != nil {
		t.Fatal(err)
	}
	seen = make(map[string]bool)
	for _, run := range result.Runs {
		seen[run.ID] = true
	}
	if len(seen) != 2 || !seen["first"] || !seen["same-project"] {
		t.Fatalf("project filter widened or lost worker visibility: %+v", seen)
	}
	if len(result.AppliedFilter) != 1 || result.AppliedFilter["project_id"] != "p-one" {
		t.Fatalf("missing project filter acknowledgment: %s", filtered)
	}
	inaccessible := f.call("GET", "/v1/runs?project_id=p-two", token, nil, http.StatusOK, "")
	unknown := f.call("GET", "/v1/runs?project_id=p-unknown", token, nil, http.StatusOK, "")
	assertEmptyFiltered := func(body []byte, project string) {
		t.Helper()
		var response struct {
			Runs          []Run             `json:"runs"`
			AppliedFilter map[string]string `json:"applied_filter"`
		}
		if err := json.Unmarshal(body, &response); err != nil || response.Runs == nil || len(response.Runs) != 0 || len(response.AppliedFilter) != 1 || response.AppliedFilter["project_id"] != project {
			t.Fatalf("filtered response returned runs or wrong acknowledgment: %s (%v)", body, err)
		}
	}
	assertEmptyFiltered(inaccessible, "p-two")
	assertEmptyFiltered(unknown, "p-unknown")
	if err := json.Unmarshal(f.call("GET", "/v1/runs?project_id=p-two", "", nil, http.StatusOK, ""), &result); err != nil || len(result.Runs) != 1 || result.Runs[0].ID != "other-project" {
		t.Fatalf("owner project filter returned %+v: %v", result.Runs, err)
	}
	if len(result.AppliedFilter) != 1 || result.AppliedFilter["project_id"] != "p-two" {
		t.Fatal("owner project filter acknowledgment did not match")
	}
	for _, path := range []string{
		"/v1/runs?project_id=",
		"/v1/runs?project_id=p-one&project_id=p-two",
		"/v1/runs?project_id=p-two;ignored&project_id=p-one",
		"/v1/runs?unrelated=bad;value",
	} {
		f.call("GET", path, token, nil, http.StatusBadRequest, "")
	}

	legacyToken := "token-legacy-one"
	legacyList := f.call("GET", "/v1/runs", legacyToken, nil, http.StatusOK, "")
	if err := json.Unmarshal(legacyList, &result); err != nil || len(result.Runs) != 1 || result.Runs[0].ID != "legacy-one" {
		t.Fatalf("legacy own run disappeared from unfiltered list: %s (%v)", legacyList, err)
	}
	assertEmptyFiltered(f.call("GET", "/v1/runs?project_id=p-one", legacyToken, nil, http.StatusOK, ""), "p-one")
	f.call("GET", "/v1/runs/legacy-one", legacyToken, nil, http.StatusOK, "")
	f.call("GET", "/v1/runs/legacy-two", legacyToken, nil, http.StatusForbidden, "")
	f.call("GET", "/v1/runs/known-legacy-path", legacyToken, nil, http.StatusForbidden, "")
	f.call("GET", "/v1/runs/legacy-one", "token-known-legacy-path", nil, http.StatusForbidden, "")
	f.call("GET", "/v1/workers/w-legacy-one/questions/q-legacy-one", legacyToken, nil, http.StatusOK, "")
	question := "/v1/workers/w-other-project/questions/q-other-project"
	f.call("GET", question, token, nil, http.StatusForbidden, "")
	f.call("GET", question, "token-other-project", nil, http.StatusOK, "")
	f.call("GET", question, "", nil, http.StatusOK, "")
}
