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
		Runs []Run `json:"runs"`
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

	legacyToken := "token-legacy-one"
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
