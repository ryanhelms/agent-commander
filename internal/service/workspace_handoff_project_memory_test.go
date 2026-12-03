package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A disabled-start response must stop at the registered owner route without
// persisting state or scheduling a turn in the same-path foreign project.
func TestWorkspaceHandoffProjectRouteMemory(t *testing.T) {
	const path = "/synthetic/shared-checkout"
	anchor := &Run{ID: "anchor", ProjectID: "p-one", Path: path, Client: "claude", Status: "completed"}
	foreignWorker := &Worker{ID: "w-foreign", RunID: "foreign", Role: "coordinator", Host: "localhost", State: "idle", Control: &WorkerControl{Generation: 1}}
	foreign := &Run{ID: "foreign", ProjectID: "p-two", Path: path, Client: "claude", Status: "running", CoordinatorID: foreignWorker.ID, Workers: []*Worker{foreignWorker}, WorkspaceHandoffDestination: "team-workspace"}
	s := newSectionTestService(nil, anchor, foreign)
	// Unexpected persistence cannot create a temporary state file here.
	s.path = "/dev/null/state.json"
	mux := newRouteMux()
	s.registerTeamRoutes(mux)
	before, err := json.Marshal(s.state.document(false))
	if err != nil {
		t.Fatal(err)
	}
	in := workspaceHandoffInput{Workspace: "team-workspace", Anchor: anchor.ID, Title: "Handoff", Text: "Review the work", ExpiresAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)}
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	const route = "/v1/network/workspace-handoffs/route-handoff"
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, route, bytes.NewReader(body)))
	var response struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != http.StatusConflict || response.Code != "workspace_auto_start_disabled" {
		t.Fatalf("wrong disabled-start response: %d %s (%v)", w.Code, w.Body.String(), err)
	}
	after, err := json.Marshal(s.state.document(false))
	if err != nil || !bytes.Equal(before, after) || len(foreignWorker.Control.Messages) != 0 || len(s.teamsState().WorkspaceHandoffs) != 0 {
		t.Fatalf("disabled-start request changed state: %v", err)
	}
	unread := &projectOpenUnreadableBody{}
	req := httptest.NewRequest(http.MethodPost, route, unread)
	req.Header.Set("Authorization", "Bearer synthetic-worker")
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden || unread.read {
		t.Fatalf("worker reached owner route: status %d, read %v", w.Code, unread.read)
	}
}

// This uses the real endpoint with synthetic state and a pre-verified launch
// result. The outcome's launch/commit callbacks are not invoked.
func TestWorkspaceHandoffProjectRoutingMemory(t *testing.T) {
	const path = "/synthetic/shared-checkout"
	const workspace = "team-workspace"
	run := func(id, project, status string) *Run {
		worker := &Worker{ID: "w-" + id, RunID: id, Role: "coordinator", Host: "localhost", State: "idle", Control: &WorkerControl{Generation: 1}}
		return &Run{ID: id, Project: "Project", ProjectID: project, Path: path, Client: "claude", Status: status, CoordinatorID: worker.ID, Workers: []*Worker{worker}}
	}
	call := func(t *testing.T, s *service, in workspaceHandoffInput, id string) (outcome, error) {
		t.Helper()
		body, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/v1/network/workspace-handoffs/"+id, nil)
		req.SetPathValue("handoff", id)
		ctx := context.WithValue(req.Context(), bodyKey{}, body)
		ctx = context.WithValue(ctx, launchCheckKey{}, launchPreparation{input: launchPrerequisites{path: path, client: "claude"}, projectPath: path})
		return s.postWorkspaceHandoff(req.WithContext(ctx), "")
	}
	input := func() workspaceHandoffInput {
		return workspaceHandoffInput{Workspace: workspace, Anchor: "anchor", Title: "Handoff", Text: "Review the work", ExpiresAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)}
	}
	for _, tc := range []struct {
		name, anchor, candidate string
		wantReuse               bool
	}{
		{"same project", "p-one", "p-one", true},
		{"different projects same path", "p-one", "p-two", false},
		{"legacy anchor versus identified candidate", "", "p-two", false},
		{"identified anchor versus legacy candidate", "p-one", "", false},
		{"both legacy", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			anchor := run("anchor", tc.anchor, "completed")
			candidate := run("candidate", tc.candidate, "running")
			candidate.WorkspaceHandoffDestination = workspace
			s := newSectionTestService(nil, anchor, candidate)
			in := input()
			result, err := call(t, s, in, "handoff")
			if err != nil {
				t.Fatalf("handoff failed: %v", err)
			}
			if !tc.wantReuse {
				if result.code != http.StatusConflict || result.mutated || len(candidate.Workers[0].Control.Messages) != 0 || len(s.teamsState().WorkspaceHandoffs) != 0 || len(s.agentsState().Runs) != 2 {
					t.Fatalf("different project accepted with auto-start disabled: %+v", result)
				}
				return
			}
			status, ok := result.body.(workspaceHandoffStatus)
			if !ok || result.code != http.StatusAccepted || !result.mutated || status.Run != candidate.ID || status.Worker != candidate.CoordinatorID || status.Operation == "" || len(candidate.Workers[0].Control.Messages) != 1 {
				t.Fatalf("matching coordinator not selected: %+v", result)
			}
			message := candidate.Workers[0].Control.Messages[0]
			if message.Text != in.Text || message.WorkspaceHandoffID != "handoff" || message.ID != status.Operation {
				t.Fatalf("wrong queued message: %+v", message)
			}
			replay, err := call(t, s, in, "handoff")
			replayStatus, ok := replay.body.(workspaceHandoffStatus)
			if err != nil || !ok || replay.code != http.StatusOK || replay.mutated || replayStatus.Run != status.Run || replayStatus.Worker != status.Worker || replayStatus.Operation != status.Operation || len(candidate.Workers[0].Control.Messages) != 1 {
				t.Fatalf("replay changed routing or duplicated message: %+v, %v", replay, err)
			}
			in.Text = "different intent"
			_, err = call(t, s, in, "handoff")
			if err == nil {
				t.Fatal("changed handoff intent unexpectedly replayed")
			}
			if len(candidate.Workers[0].Control.Messages) != 1 {
				t.Fatal("conflicting retry queued a second message")
			}
		})
	}
	t.Run("scan past newer foreign project", func(t *testing.T) {
		anchor := run("anchor", "p-one", "completed")
		matching := run("matching", "p-one", "running")
		matching.WorkspaceHandoffDestination = workspace
		foreign := run("foreign", "p-two", "running")
		foreign.WorkspaceHandoffDestination = workspace
		s := newSectionTestService(nil, anchor, matching, foreign)
		result, err := call(t, s, input(), "scan-handoff")
		status, ok := result.body.(workspaceHandoffStatus)
		if err != nil || !ok || result.code != http.StatusAccepted || status.Run != matching.ID ||
			status.Worker != matching.CoordinatorID || len(matching.Workers[0].Control.Messages) != 1 ||
			len(foreign.Workers[0].Control.Messages) != 0 {
			t.Fatalf("did not scan past foreign project to matching coordinator: %+v, %v", result, err)
		}
	})
	t.Run("replay preserves reserved binding", func(t *testing.T) {
		anchor := run("anchor", "p-one", "completed")
		candidate := run("candidate", "p-one", "running")
		candidate.WorkspaceHandoffDestination = workspace
		s := newSectionTestService(nil, anchor, candidate)
		in := input()
		first, err := call(t, s, in, "bound-handoff")
		bound, ok := first.body.(workspaceHandoffStatus)
		if err != nil || !ok || first.code != http.StatusAccepted || bound.Run != candidate.ID {
			t.Fatalf("initial reservation failed: %+v, %v", first, err)
		}
		candidate.ProjectID = "p-other"
		replay, err := call(t, s, in, "bound-handoff")
		got, ok := replay.body.(workspaceHandoffStatus)
		if err != nil || !ok || replay.code != http.StatusOK || replay.mutated ||
			got.Run != bound.Run || got.Worker != bound.Worker || got.Operation != bound.Operation ||
			len(candidate.Workers[0].Control.Messages) != 1 {
			t.Fatalf("replay changed the reserved binding: %+v, %v", replay, err)
		}
	})
	t.Run("anchor itself", func(t *testing.T) {
		anchor := run("anchor", "p-one", "running")
		foreign := run("foreign", "p-two", "running")
		foreign.WorkspaceHandoffDestination = workspace
		s := newSectionTestService(nil, anchor, foreign)
		result, err := call(t, s, input(), "anchor-handoff")
		status, ok := result.body.(workspaceHandoffStatus)
		if err != nil || !ok || status.Run != anchor.ID || len(anchor.Workers[0].Control.Messages) != 1 || len(foreign.Workers[0].Control.Messages) != 0 {
			t.Fatalf("anchor not selected: %+v, %v", result, err)
		}
	})
	t.Run("auto-start inherits anchor project", func(t *testing.T) {
		anchor := run("anchor", "p-one", "completed")
		foreign := run("foreign", "p-two", "running")
		foreign.WorkspaceHandoffDestination = workspace
		s := newSectionTestService(nil, anchor, foreign)
		in := input()
		in.AutoStart = true
		result, err := call(t, s, in, "new-handoff")
		status, ok := result.body.(workspaceHandoffStatus)
		if err != nil || !ok || result.code != http.StatusAccepted || !result.mutated || status.Run == foreign.ID || status.Run == anchor.ID || len(s.agentsState().Runs) != 3 || len(foreign.Workers[0].Control.Messages) != 0 {
			t.Fatalf("new run not reserved: %+v, %v", result, err)
		}
		created := s.run(status.Run)
		if created == nil || created.ProjectID != anchor.ProjectID || created.Path != anchor.Path || created.CoordinatorID != status.Worker {
			t.Fatalf("new run lost anchor identity: %+v", created)
		}
		// The callbacks are intentionally not executed: there is no launch or persistence.
		replay, err := call(t, s, in, "new-handoff")
		replayStatus, ok := replay.body.(workspaceHandoffStatus)
		if err != nil || !ok || replay.code != http.StatusOK || replay.mutated || replayStatus.Run != status.Run || replayStatus.Worker != status.Worker || len(s.agentsState().Runs) != 3 {
			t.Fatalf("new-run retry duplicated reservation: %+v, %v", replay, err)
		}
	})
}
