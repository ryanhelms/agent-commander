package service

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const networkOperationPath = "/v1/network/coordinator-operation"

func TestNetworkOperationOwnersAndSourcesStayScopedAcrossRestart(t *testing.T) {
	f := newFixture(t)
	first, second := f.run(), f.run()
	delegate := f.delegate(second, "peer")
	at := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	origin := strings.Repeat("a", 64)
	record := func(coordinator LaunchSpec, state string, when time.Time, source string) networkOperationUpdate {
		return networkOperationUpdate{RunID: coordinator.RunID, SourceID: source,
			networkOperation: networkOperation{OperationID: "reused-id", WorkerID: coordinator.ID, State: state, ObservedAt: when}}
	}
	firstRecord := record(first, "processing", at, origin)
	f.call("POST", networkOperationPath, first.Token, firstRecord, 403, "")
	mismatched := firstRecord
	mismatched.RunID = second.RunID
	f.call("POST", networkOperationPath, "", mismatched, 403, "")
	f.call("POST", networkOperationPath, "", record(delegate, "queued", at, origin), 403, "")
	malformed := firstRecord
	malformed.SourceID = strings.ToUpper(origin)
	f.call("POST", networkOperationPath, "", malformed, 400, "")
	malformed = firstRecord
	malformed.State = "made-up"
	f.call("POST", networkOperationPath, "", malformed, 400, "")
	malformed = firstRecord
	malformed.ObservedAt = time.Now().Add(10 * time.Minute)
	f.call("POST", networkOperationPath, "", malformed, 400, "")

	check := func(coordinator LaunchSpec, state string, when time.Time) {
		t.Helper()
		path := "/v1/runs/" + coordinator.RunID
		raw := f.call("GET", path+"?view=ag-ui", "", nil, 200, "")
		var result struct {
			NetworkOperations []networkOperation `json:"network_operations"`
		}
		if err := json.Unmarshal(raw, &result); err != nil || len(result.NetworkOperations) != 1 {
			t.Fatalf("network operation wire: %s (%v)", raw, err)
		}
		expected := record(coordinator, state, when, origin).networkOperation
		got := result.NetworkOperations[0]
		if got != expected || bytes.Contains(raw, []byte("source_id")) || bytes.Contains(raw, []byte(origin)) {
			t.Fatalf("got %+v, want %+v and no source data", got, expected)
		}
		for _, view := range []string{path, path + "?view=ag-ui", "/v1/runs"} {
			if body := f.call("GET", view, coordinator.Token, nil, 200, ""); bytes.Contains(body, []byte("network_operations")) {
				t.Fatalf("worker credential read private operations on %s", view)
			}
		}
	}
	f.call("POST", networkOperationPath, "", firstRecord, 200, "")
	f.call("POST", networkOperationPath, "", firstRecord, 200, "")
	f.call("POST", networkOperationPath, "", record(first, "queued", at, origin), 200, "")
	f.call("POST", networkOperationPath, "", record(first, "queued", at.Add(-time.Second), origin), 200, "")
	f.call("POST", networkOperationPath, "", record(second, "queued", at, origin), 200, "")
	check(first, "processing", at)
	check(second, "queued", at)

	f.call("POST", "/v1/workers/"+first.ID+"/state", first.Token, map[string]string{"state": "completed"}, 200, "")
	f.call("POST", networkOperationPath, "", record(first, "completed", at.Add(time.Second), origin), 200, "")
	check(first, "completed", at.Add(time.Second))
	f.call("POST", networkOperationPath, "", record(first, "processing", at, strings.Repeat("b", 64)), 200, "")
	check(first, "delivery_unknown", at.Add(time.Second))
	check(second, "queued", at)

	reopened, err := New(f.dir, f.p)
	if err != nil {
		t.Fatal(err)
	}
	f.api = reopened
	f.call("POST", networkOperationPath, "", record(first, "completed", at.Add(2*time.Second), origin), 200, "")
	check(first, "delivery_unknown", at.Add(2*time.Second))
	check(second, "queued", at)
}

func TestNetworkOperationWorkspacePublishesScopedDeltasAndSnapshot(t *testing.T) {
	f := newFixture(t)
	coordinator := f.run()
	record := networkOperationUpdate{RunID: coordinator.RunID, SourceID: strings.Repeat("c", 64),
		networkOperation: networkOperation{OperationID: "receipt-removed-on-worker-api", WorkerID: coordinator.ID,
			State: "queued", ObservedAt: time.Now().UTC().Add(-time.Second)}}

	server := httptest.NewServer(f.api)
	defer server.Close()
	client := server.Client()
	client.Timeout = 5 * time.Second
	open := func() (*http.Response, *bufio.Scanner) {
		t.Helper()
		res, err := client.Get(server.URL + "/v1/ag-ui/events?projection=incremental")
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			t.Fatal(res.Status)
		}
		return res, bufio.NewScanner(res.Body)
	}
	readFrame := func(scanner *bufio.Scanner, field string) string {
		t.Helper()
		for scanner.Scan() {
			if data, ok := strings.CutPrefix(scanner.Text(), "data: "); ok && strings.Contains(data, field) {
				if strings.Contains(data, record.SourceID) || strings.Contains(data, "source_id") {
					t.Fatal("workspace published a private source identity")
				}
				return data
			}
		}
		t.Fatalf("workspace did not publish %s: %v", field, scanner.Err())
		return ""
	}
	first, events := open()
	defer first.Body.Close()
	readFrame(events, "STATE_SNAPSHOT")
	f.call("POST", networkOperationPath, "", record, 200, "")
	delta := readFrame(events, "/runs/0/network_operations")
	if !strings.Contains(delta, `"state":"queued"`) || !strings.Contains(delta, record.OperationID) {
		t.Fatalf("bad queued delta: %s", delta)
	}
	record.State = "completed"
	record.ObservedAt = record.ObservedAt.Add(time.Second)
	f.call("POST", networkOperationPath, "", record, 200, "")
	delta = readFrame(events, "/runs/0/network_operations")
	if !strings.Contains(delta, `"state":"completed"`) {
		t.Fatalf("bad completion delta: %s", delta)
	}
	reconnected, snapshots := open()
	defer reconnected.Body.Close()
	if frame := readFrame(snapshots, "STATE_SNAPSHOT"); !strings.Contains(frame, `"state":"completed"`) {
		t.Fatalf("reconnection lost receipt state: %s", frame)
	}
}

func TestNetworkOperationRetentionBoundsPrivateSourceBookkeeping(t *testing.T) {
	run := &Run{ID: "r"}
	svc := &service{}
	now := time.Now()
	update := networkOperationUpdate{RunID: run.ID, SourceID: strings.Repeat("a", 64),
		networkOperation: networkOperation{WorkerID: "w", State: "completed"}}
	for i := range networkOperationLimit + 1 {
		update.OperationID = fmt.Sprintf("operation-%03d", i)
		update.ObservedAt = now.Add(time.Duration(i) * time.Second)
		if !svc.reconcileNetworkOperation(run, update) {
			t.Fatalf("did not accept operation %s", update.OperationID)
		}
	}
	if len(run.NetworkOperations) != networkOperationLimit || len(svc.state.NetworkOperationSources) != networkOperationLimit {
		t.Fatal("receipt rows and private source bookkeeping must use the same storage bound")
	}
	update.OperationID, update.ObservedAt = "operation-000", now
	if svc.reconcileNetworkOperation(run, update) {
		t.Fatal("replayed evicted observation displaced a newer one")
	}
	if _, found := svc.state.NetworkOperationSources[update.scopeKey(run.ID)]; found {
		t.Fatal("evicted receipt retained private source bookkeeping")
	}
}
