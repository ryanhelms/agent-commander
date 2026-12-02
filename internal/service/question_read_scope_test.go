package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestQuestionReadRequiresOwnerOrRequestingWorker(t *testing.T) {
	f := newFixture(t)
	coordinator := f.run()
	worker := f.delegate(coordinator, "requester")
	sibling := f.delegate(coordinator, "sibling")
	otherDir := filepath.Join(f.dir, "other-project")
	if err := os.Mkdir(otherDir, 0700); err != nil {
		t.Fatal(err)
	}
	f.call("POST", "/v1/runs", "", map[string]string{"path": otherDir, "task": "other project", "client": "codex"}, 201, "")
	otherProject := f.launched()
	workerPath := "/v1/workers/" + worker.ID
	ask := func(text string) Question {
		t.Helper()
		var q Question
		if err := json.Unmarshal(f.call("POST", workerPath+"/questions", worker.Token, map[string]string{"question": text}, 201, ""), &q); err != nil {
			t.Fatal(err)
		}
		return q
	}
	check := func(q Question, status string) {
		t.Helper()
		path := workerPath + "/questions/" + q.ID
		for _, token := range []string{"", worker.Token} {
			var got Question
			if err := json.Unmarshal(f.call("GET", path, token, nil, 200, ""), &got); err != nil || got.ID != q.ID || got.WorkerID != worker.ID || got.Status != status || got.Question != q.Question {
				t.Fatalf("authorized question read: %+v (%v)", got, err)
			}
		}
		for _, token := range []string{coordinator.Token, sibling.Token, otherProject.Token} {
			f.call("GET", path, token, nil, 403, "")
		}
		f.call("GET", path, "invalid-token", nil, 401, "")
		f.call("GET", "/v1/workers/"+sibling.ID+"/questions/"+q.ID, worker.Token, nil, 404, "")
	}
	answered := ask("Which option?")
	check(answered, "pending")
	f.call("POST", "/v1/requests/"+answered.ID+"/reply", "", map[string]string{"answer": "first"}, 200, "")
	check(answered, "answered")
	cancelled := ask("Is the old question still needed?")
	f.call("POST", workerPath+"/questions/"+cancelled.ID+"/withdraw", worker.Token, nil, 200, "")
	check(cancelled, "cancelled")
}

func TestQuestionReadPreservesDisconnectedDelivery(t *testing.T) {
	f := newFixture(t)
	launcher := continuityLauncher{recorder: f.p}
	var err error
	f.api, err = New(f.dir, launcher)
	if err != nil {
		t.Fatal(err)
	}
	coordinator := f.run()
	sibling := f.delegate(coordinator, "sibling")
	f.call("POST", "/v1/runs/"+coordinator.RunID+"/workers", coordinator.Token, map[string]string{
		"name": "remote", "task": "read remote source", "host": "test-linux",
	}, 201, "remote")
	worker := f.launched()
	path := "/v1/workers/" + worker.ID
	f.call("POST", path+"/native-session", "", NativeSession{HarnessInstance: "ssh-test-linux-claude", SessionID: "original-session"}, 200, "")
	f.call("POST", path+"/state", worker.Token, map[string]string{"state": "working"}, 200, "")
	f.call("POST", path+"/control/ready", worker.Token, struct{}{}, 200, "")
	var q Question
	if err := json.Unmarshal(f.call("POST", path+"/questions", worker.Token, map[string]string{"question": "Remote question?"}, 201, ""), &q); err != nil {
		t.Fatal(err)
	}
	f.call("POST", "/v1/requests/"+q.ID+"/reply", "", map[string]string{"answer": "answer"}, 200, "")
	f.call("POST", path+"/control/finish", worker.Token, map[string]string{"state": "disconnected"}, 200, "")
	questionPath := path + "/questions/" + q.ID
	f.call("GET", questionPath, worker.Token, nil, 409, "")
	f.call("GET", questionPath, sibling.Token, nil, 403, "")
	var got Question
	if err := json.Unmarshal(f.call("GET", questionPath, "", nil, 200, ""), &got); err != nil || got.Status != "answered" || got.Delivery != "unknown" || got.Answer != "answer" {
		t.Fatalf("owner lost disconnected delivery evidence: %+v (%v)", got, err)
	}
}
