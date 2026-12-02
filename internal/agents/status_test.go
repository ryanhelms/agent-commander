package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/localapi"
)

func TestStatusOmitsTerminalChurnAndKeepsCoordination(t *testing.T) {
	run := []byte(`{"id":"run","coordinator_id":"parent","workers":[{"id":"child","name":"Review","parent_id":"parent","state":"completed","result":"Reviewed","output":"TOKEN-LIKE-CONSOLE-TEXT"}],"requests":[{"id":"q","worker_id":"child","question":"Which version?","status":"answered","answer":"v2"}]}`)
	got, err := projectStatus(run)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"parent_id":"parent"`, `"state":"completed"`, `"result":"Reviewed"`, `"question":"Which version?"`, `"answer":"v2"`} {
		if !bytes.Contains(got, []byte(field)) {
			t.Fatalf("missing %s in %s", field, got)
		}
	}
	if bytes.Contains(got, []byte("output")) || bytes.Contains(got, []byte("TOKEN-LIKE-CONSOLE-TEXT")) {
		t.Fatal("MCP status disclosed console output")
	}
	changedOutput := bytes.ReplaceAll(run, []byte("TOKEN-LIKE-CONSOLE-TEXT"), []byte("different output"))
	again, err := projectStatus(changedOutput)
	if err != nil || !bytes.Equal(again, got) {
		t.Fatal("console-only change should not wake status wait")
	}
	changedResult := bytes.ReplaceAll(run, []byte("Reviewed"), []byte("Found an issue"))
	again, err = projectStatus(changedResult)
	if err != nil || bytes.Equal(again, got) {
		t.Fatal("new worker findings should wake status wait")
	}
}

func TestStatusKeepsRequestChoicesAndWakesOnHandback(t *testing.T) {
	run := []byte(`{"id":"run","workers":[{"id":"child","control":{"held":true,"generation":2,"messages":[{"text":"private input"}]}}],"requests":[{"id":"q","worker_id":"child","question":"Can I proceed?","status":"pending","choices":[{"id":"allow-once","label":"Run once"}]}]}`)
	before, err := projectStatus(run)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"held":true`, `"id":"allow-once"`, `"label":"Run once"`} {
		if !bytes.Contains(before, []byte(field)) {
			t.Fatalf("missing %s in %s", field, before)
		}
	}
	if bytes.Contains(before, []byte("private input")) || bytes.Contains(before, []byte("generation")) {
		t.Fatal("status disclosed unrelated worker control detail")
	}
	handback := bytes.ReplaceAll(run, []byte(`"held":true`), []byte(`"held":false`))
	after, err := projectStatus(handback)
	if err != nil || bytes.Equal(before, after) || !bytes.Contains(after, []byte(`"held":false`)) {
		t.Fatalf("status must wake on handback: %s, %v", after, err)
	}
}

func TestStatusWorkerWaitReturnsAsSoonAsDirectDelegationsAreSettled(t *testing.T) {
	for _, tc := range []struct {
		name       string
		first      string
		workerWait bool
		requests   int32
	}{
		{"already settled", "completed", true, 1},
		{"idle after a cancelled or limited turn", "idle", true, 1},
		{"still working", "working", true, 2},
		{"general wait still observes changes after settlement", "completed", false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, err := os.MkdirTemp("", "ac-status-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			socket := filepath.Join(dir, "test.sock")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			var requests atomic.Int32
			const route = "/v1/runs/run"
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != route {
					http.NotFound(w, r)
					return
				}
				state, result := tc.first, ""
				if requests.Add(1) > 1 {
					state, result = "completed", "new finding"
				}
				_, _ = fmt.Fprintf(w, `{"workers":[
					{"id":"coordinator","state":"working"},
					{"id":"child","parent_id":"coordinator","state":%q,"result":%q},
					{"id":"failed","parent_id":"coordinator","state":"failed"},
					{"id":"stopped","parent_id":"coordinator","state":"stopped"},
					{"id":"unrelated","parent_id":"child","state":"working"}
				]}`, state, result)
			})}
			go server.Serve(listener)
			t.Cleanup(func() { _ = server.Close() })
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			got, err := RunStatus(ctx, localapi.New(socket, "fixture-token"), route, "coordinator",
				StatusInput{Seconds: 30, WaitForWorkers: tc.workerWait})
			if err != nil || requests.Load() != tc.requests {
				t.Fatalf("got %s after %d fetches, want %d fetches: %v", got, requests.Load(), tc.requests, err)
			}
			wantState, wantResult := tc.first, ""
			if tc.requests == 2 {
				wantState, wantResult = "completed", "new finding"
			}
			var snapshot struct {
				Workers []struct {
					ID     string `json:"id"`
					State  string `json:"state"`
					Result string `json:"result"`
				} `json:"workers"`
			}
			if err := json.Unmarshal(got, &snapshot); err != nil {
				t.Fatal(err)
			}
			if len(snapshot.Workers) != 5 {
				t.Fatalf("returned the wrong workers: %s", got)
			}
			child := snapshot.Workers[1]
			if child.ID != "child" || child.State != wantState || child.Result != wantResult {
				t.Fatalf("returned the wrong status snapshot: %s", got)
			}
		})
	}
}

// The wait compares the projection, so console-only churn must not wake it.
// At its deadline the existing implementation returns the first snapshot.
func TestStatusWaitIgnoresOutputChurnAndReturnsInitialSnapshot(t *testing.T) {
	dir, err := os.MkdirTemp("", "ac-status-timeout-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	listener, err := net.Listen("unix", filepath.Join(dir, "s.sock"))
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		_, _ = fmt.Fprintf(w, `{"workers":[{"id":"worker","state":"working","output":%q}]}`, fmt.Sprint(n))
	})}
	go server.Serve(listener)
	t.Cleanup(func() { _ = server.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got, err := RunStatus(ctx, localapi.New(filepath.Join(dir, "s.sock"), "token"), "/v1/runs/run", "worker", StatusInput{Seconds: 1})
	if err != nil || requests.Load() < 2 || bytes.Contains(got, []byte("output")) || !bytes.Contains(got, []byte(`"state":"working"`)) {
		t.Fatalf("status %s, %d requests: %v", got, requests.Load(), err)
	}
}

func TestStatusWaitParentCancellation(t *testing.T) {
	dir, err := os.MkdirTemp("", "ac-status-cancel-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	listener, err := net.Listen("unix", filepath.Join(dir, "s.sock"))
	if err != nil {
		t.Fatal(err)
	}
	first := make(chan struct{}, 1)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"workers":[]}`))
		first <- struct{}{}
	})}
	go server.Serve(listener)
	t.Cleanup(func() { _ = server.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() {
		_, err := RunStatus(ctx, localapi.New(filepath.Join(dir, "s.sock"), "token"), "/v1/runs/run", "worker", StatusInput{Seconds: 30})
		result <- err
	}()
	select {
	case <-first:
		cancel()
	case <-time.After(5 * time.Second):
		t.Fatal("first request never arrived")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("status did not cancel")
	}
}

func TestStatusWaitReturnsInitialSnapshotIfPollMissesDeadline(t *testing.T) {
	dir, err := os.MkdirTemp("", "ac-status-stale-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	listener, err := net.Listen("unix", filepath.Join(dir, "s.sock"))
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			_, _ = w.Write([]byte(`{"workers":[{"id":"child","state":"working","result":"first"}]}`))
			return
		}
		<-r.Context().Done()
	})}
	go server.Serve(listener)
	t.Cleanup(func() { _ = server.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got, err := RunStatus(ctx, localapi.New(filepath.Join(dir, "s.sock"), "token"), "/v1/runs/run", "worker", StatusInput{Seconds: 1})
	if err != nil || requests.Load() < 2 || !bytes.Contains(got, []byte(`"result":"first"`)) {
		t.Fatalf("status %s, %d requests: %v", got, requests.Load(), err)
	}
}
