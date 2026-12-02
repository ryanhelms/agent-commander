package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type blockedStopLauncher struct {
	continuityLauncher
	stopEntered chan string
	finishStop  chan struct{}
}

func (p blockedStopLauncher) Stop(ctx context.Context, id string) error {
	p.stopEntered <- id
	select {
	case <-p.finishStop:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestStoppedSupervisorCannotControlChild(t *testing.T) {
	f := newFixture(t)
	coordinator := f.run()
	parent := f.delegate(coordinator, "parent")
	child := f.delegate(parent, "child")
	childPath := "/v1/workers/" + child.ID
	f.call("POST", childPath+"/state", child.Token, map[string]string{"state": "working"}, 200, "")
	f.call("POST", childPath+"/control/ready", child.Token, struct{}{}, 200, "")
	ask := func(text string) Question {
		t.Helper()
		var q Question
		if err := json.Unmarshal(f.call("POST", childPath+"/questions", child.Token, map[string]string{"question": text}, 201, ""), &q); err != nil {
			t.Fatal(err)
		}
		return q
	}
	first := ask("First question?")
	f.call("POST", "/v1/requests/"+first.ID+"/reply", parent.Token, map[string]string{"answer": "yes"}, 200, "")
	second := ask("Second question?")
	message := map[string]string{"text": "Follow up"}
	messagePath := childPath + "/messages"
	queued := f.call("POST", messagePath, parent.Token, message, 202, "same-message")
	if replay := f.call("POST", messagePath, parent.Token, message, 200, "same-message"); string(replay) != string(queued) {
		t.Fatalf("active supervisor receipt changed: %s / %s", queued, replay)
	}
	f.call("POST", "/v1/workers/"+parent.ID+"/stop", "", struct{}{}, 202, "")
	select {
	case id := <-f.p.stops:
		if id != parent.ID {
			t.Fatalf("stopped %q, want %q", id, parent.ID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("parent stop not dispatched")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		var run Run
		if err := json.Unmarshal(f.call("GET", "/v1/runs/"+coordinator.RunID, "", nil, 200, ""), &run); err != nil {
			t.Fatal(err)
		}
		for _, worker := range run.Workers {
			if worker.ID == parent.ID && worker.State == "stopped" {
				goto stopped
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("parent did not reach stopped state")
		}
		time.Sleep(time.Millisecond)
	}
stopped:
	f.call("POST", "/v1/requests/"+second.ID+"/reply", parent.Token, map[string]string{"answer": "yes"}, 403, "")
	f.call("POST", messagePath, parent.Token, message, 403, "same-message")
	f.call("POST", childPath+"/interrupt", parent.Token, struct{}{}, 403, "")
	f.call("POST", childPath+"/stop", parent.Token, struct{}{}, 403, "")
	// Owner and the still-active coordinator retain their existing authority.
	f.call("POST", "/v1/requests/"+second.ID+"/reply", "", map[string]string{"answer": "yes"}, 200, "")
	f.call("POST", childPath+"/stop", coordinator.Token, struct{}{}, 202, "")
	select {
	case id := <-f.p.stops:
		if id != child.ID {
			t.Fatalf("stopped %q, want %q", id, child.ID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("child stop not dispatched")
	}
	deadline = time.Now().Add(3 * time.Second)
	for {
		var run Run
		if err := json.Unmarshal(f.call("GET", "/v1/runs/"+coordinator.RunID, "", nil, 200, ""), &run); err != nil {
			t.Fatal(err)
		}
		for _, worker := range run.Workers {
			if worker.ID == child.ID && worker.State == "stopped" {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not reach stopped state")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestWorkerControlActorStateGate(t *testing.T) {
	worker := &Worker{ID: "w-parent", State: "working"}
	run := &Run{ID: "r-one", Status: "running", Workers: []*Worker{worker}}
	other := &Run{ID: "r-other", Status: "running"}
	s := newSectionTestService(nil, run, other)
	for _, state := range []string{"starting", "working", "waiting", "idle", "completed", "failed", "disconnected"} {
		worker.State = state
		if !s.workerActorMayControl(run, worker.ID) {
			t.Errorf("changed pre-existing behavior for worker state %q", state)
		}
	}
	for _, state := range []string{"stopping", "stopped"} {
		worker.State = state
		if s.workerActorMayControl(run, worker.ID) {
			t.Errorf("accepted worker state %q", state)
		}
		worker.State, run.Status = "working", state
		if s.workerActorMayControl(run, worker.ID) {
			t.Errorf("accepted run state %q", state)
		}
		if !s.workerActorMayControl(run, "") {
			t.Errorf("rejected local owner for run state %q", state)
		}
		run.Status = "running"
	}
	if s.workerActorMayControl(other, worker.ID) || s.workerActorMayControl(run, "missing") {
		t.Fatal("accepted missing or cross-run actor")
	}
}

func TestStoppedSupervisorCannotReconcileDuringHistoryRead(t *testing.T) {
	f := newFixture(t)
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var question Question
	launcher := continuityLauncher{recorder: f.p}
	launcher.history = func(_ NativeSession, _, cursor string) (json.RawMessage, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		if cursor == "" {
			return json.Marshal(map[string]any{"nextCursor": "page2", "observations": []map[string]any{{"tool": map[string]string{
				"callId": "wait", "phase": "started", "name": "mcp__commander__commander_wait",
				"summary": fmt.Sprintf(`{"request_id":%q}`, question.ID),
			}}}})
		}
		observed := question
		observed.Status, observed.Answer = "answered", "sentinel answer"
		value, _ := json.Marshal(observed)
		content, _ := json.Marshal([]map[string]string{{"type": "text", "text": string(value)}})
		return json.Marshal(map[string]any{"observations": []map[string]any{{"tool": map[string]string{
			"callId": "wait", "phase": "completed", "summary": string(content),
		}}}})
	}
	var err error
	stops := blockedStopLauncher{continuityLauncher: launcher, stopEntered: make(chan string, 1), finishStop: make(chan struct{})}
	f.api, err = New(f.dir, stops)
	if err != nil {
		t.Fatal(err)
	}
	coordinator := f.run()
	parent := f.delegate(coordinator, "parent")
	runPath := "/v1/runs/" + coordinator.RunID
	f.call("POST", runPath+"/workers", parent.Token, map[string]string{"name": "child", "task": "review", "host": "test-linux"}, 201, "child")
	child := f.launched()
	path := "/v1/workers/" + child.ID
	f.call("POST", path+"/native-session", "", NativeSession{HarnessInstance: "ssh-test-linux-claude", SessionID: "original"}, 200, "")
	f.call("POST", path+"/state", child.Token, map[string]string{"state": "working"}, 200, "")
	f.call("POST", path+"/control/ready", child.Token, struct{}{}, 200, "")
	if err := json.Unmarshal(f.call("POST", path+"/questions", child.Token, map[string]string{"question": "test"}, 201, ""), &question); err != nil {
		t.Fatal(err)
	}
	f.call("POST", "/v1/requests/"+question.ID+"/reply", parent.Token, map[string]string{"answer": "sentinel answer"}, 200, "")
	f.call("POST", path+"/control/finish", child.Token, map[string]string{"state": "disconnected"}, 200, "")
	reconcile := "/v1/requests/" + question.ID + "/reconcile"
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, reconcile, nil)
		req.Header.Set("Authorization", "Bearer "+parent.Token)
		response := httptest.NewRecorder()
		f.api.ServeHTTP(response, req)
		done <- response
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("history read did not start")
	}
	f.call("POST", "/v1/workers/"+parent.ID+"/stop", "", struct{}{}, 202, "")
	select {
	case <-stops.stopEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("stop did not run")
	}
	// Stop is still blocked in the launcher, so this checks the stopping state
	// through the real route before checking the eventual stopped state.
	f.call("POST", reconcile, parent.Token, nil, 403, "")
	close(stops.finishStop)
	deadline := time.Now().Add(3 * time.Second)
	for {
		var run Run
		if err := json.Unmarshal(f.call("GET", runPath, "", nil, 200, ""), &run); err != nil {
			t.Fatal(err)
		}
		stopped := false
		for _, worker := range run.Workers {
			if worker.ID == parent.ID && worker.State == "stopped" {
				stopped = true
			}
		}
		if stopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("parent did not stop")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	select {
	case response := <-done:
		if response.Code != http.StatusForbidden {
			t.Fatalf("in-flight reconcile got %d: %s", response.Code, response.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reconciliation did not return")
	}
	f.call("POST", reconcile, parent.Token, nil, 403, "")
	var current Question
	if err := json.Unmarshal(f.call("GET", path+"/questions/"+question.ID, "", nil, 200, ""), &current); err != nil {
		t.Fatal(err)
	}
	if current.Delivery != "unknown" {
		t.Fatalf("stopped supervisor changed delivery: %s", current.Delivery)
	}
	var evidence sshReplyEvidence
	if err := json.Unmarshal(f.call("POST", reconcile, "", nil, 200, ""), &evidence); err != nil {
		t.Fatal(err)
	}
	if evidence.Delivery != "confirmed" {
		t.Fatalf("owner recovery failed: %+v", evidence)
	}
}
