package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"agentcommander/internal/hosted"
	"agentcommander/internal/pluginstate"
)

type networkTestListener struct {
	conns chan net.Conn
	done  chan struct{}
}

func (l *networkTestListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.conns:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *networkTestListener) Close() error   { close(l.done); return nil }
func (l *networkTestListener) Addr() net.Addr { return &net.UnixAddr{Net: "unix", Name: "owner-test"} }

func networkUnixTestClient(t *testing.T, handler http.Handler) *http.Client {
	t.Helper()
	// A socket pair exercises real HTTP and the Unix ConnContext check
	// without binding a filesystem listener in the test sandbox.
	listener := &networkTestListener{conns: make(chan net.Conn), done: make(chan struct{})}
	server := &http.Server{Handler: handler, ConnContext: LocalConnContext}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
		if err != nil {
			return nil, err
		}
		clientFile, serverFile := os.NewFile(uintptr(fds[0]), "owner-client"), os.NewFile(uintptr(fds[1]), "owner-server")
		defer clientFile.Close()
		defer serverFile.Close()
		clientConn, err := net.FileConn(clientFile)
		if err != nil {
			return nil, err
		}
		serverConn, err := net.FileConn(serverFile)
		if err != nil {
			clientConn.Close()
			return nil, err
		}
		select {
		case listener.conns <- serverConn:
			return clientConn, nil
		case <-listener.done:
			err = net.ErrClosed
		case <-ctx.Done():
			err = ctx.Err()
		}
		clientConn.Close()
		serverConn.Close()
		return nil, err
	}}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

func postNetworkOperation(t *testing.T, client *http.Client, row networkOperationUpdate, want int) {
	t.Helper()
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Post("http://commander/v1/network/coordinator-operation", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("ingress got %d, want %d: %s", resp.StatusCode, want, body)
	}
}

const networkWorkspace = "/v1/ag-ui/events?projection=incremental"

func networkWorkspaceSnapshot(t *testing.T, handler http.Handler) []byte {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream := &snapshotRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	handler.ServeHTTP(stream, httptest.NewRequest("GET", networkWorkspace, nil).WithContext(ctx))
	return stream.Body.Bytes()
}

func TestNetworkCoordinatorOperationWorkspace(t *testing.T) {
	f := newFixture(t)
	coordinator, second := f.run(), f.run()
	now := time.Now().UTC()
	op := networkOperationUpdate{
		SourceID: strings.Repeat("a", 64),
		networkOperation: networkOperation{
			RunID: coordinator.RunID, WorkerID: coordinator.ID, OperationID: "shared-public-id",
			SubmittedAt: now, ObservedAt: now, State: "queued",
			Receipts: []networkOperationReceipt{{ID: strings.Repeat("b", 32), State: "pending"}},
		},
	}
	const path = "/v1/network/coordinator-operation"
	post := func(row networkOperationUpdate, conn net.Conn, header, value string, want int) {
		t.Helper()
		raw, _ := json.Marshal(row)
		r := httptest.NewRequest("POST", path, bytes.NewReader(raw))
		r = r.WithContext(LocalConnContext(r.Context(), conn))
		if header != "" {
			r.Header.Set(header, value)
		}
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("ingress got %d, want %d: %s", w.Code, want, w.Body)
		}
	}
	unix := new(net.UnixConn)
	post(op, new(net.TCPConn), "", "", 403)
	post(op, unix, "Authorization", "Bearer "+coordinator.Token, 403)
	post(op, unix, deviceHeader, "remote-peer", 403)
	crossed := op
	crossed.RunID = second.RunID
	post(crossed, unix, "", "", 403)
	post(op, unix, "", "", 200)

	client := networkUnixTestClient(t, f.api)
	malformed := op
	malformed.State = "completed"
	malformed.ObservedAt = now.Add(time.Millisecond)
	postNetworkOperation(t, client, malformed, http.StatusBadRequest)

	processing := op
	processing.ObservedAt = malformed.ObservedAt
	processing.State = "processing"
	processing.Receipts = []networkOperationReceipt{{ID: op.Receipts[0].ID, State: "processing"}}
	postNetworkOperation(t, client, processing, http.StatusOK)

	settled := op
	settled.ObservedAt = now.Add(2 * time.Millisecond)
	settled.State = "completed"
	settled.Receipts = []networkOperationReceipt{{ID: op.Receipts[0].ID, State: "completed",
		HandoffID: op.Receipts[0].ID, DeliveredAt: now}}
	f.call("POST", "/v1/workers/"+coordinator.ID+"/state", coordinator.Token, map[string]string{"state": "completed"}, 200, "")
	postNetworkOperation(t, client, settled, http.StatusOK)
	post(op, unix, "", "", 200)
	conflict := settled
	conflict.SourceID = strings.Repeat("c", 64)
	post(conflict, unix, "", "", 409)
	conflict = settled
	conflict.SubmittedAt = now.Add(-time.Second)
	post(conflict, unix, "", "", 409)
	conflict = settled
	conflict.Receipts = []networkOperationReceipt{{ID: strings.Repeat("d", 32), State: "completed"}}
	post(conflict, unix, "", "", 409)
	op.ObservedAt = now.Add(3 * time.Millisecond)
	op.State, op.Receipts[0].State = "delivery_unknown", "delivery_unknown"
	post(op, unix, "", "", 409)

	other := op
	other.RunID, other.WorkerID = second.RunID, second.ID
	other.Receipts = []networkOperationReceipt{{ID: strings.Repeat("e", 32), State: "delivery_unknown"}}
	active := other
	active.ObservedAt = now
	active.State, active.Receipts = "queued", []networkOperationReceipt{{ID: other.Receipts[0].ID, State: "pending"}}
	postNetworkOperation(t, client, active, http.StatusOK)
	postNetworkOperation(t, client, other, http.StatusOK)
	if live := networkWorkspaceSnapshot(t, f.api); !bytes.Contains(live, []byte(`"receipt_id":"`+other.Receipts[0].ID+`","state":"delivery_unknown"`)) {
		t.Fatalf("retirement update did not reach the running owner projection: %s", live)
	}

	var err error
	f.api, err = New(f.dir, f.p)
	if err != nil {
		t.Fatal(err)
	}
	owner := networkWorkspaceSnapshot(t, f.api)
	if bytes.Contains(owner, []byte("source_id")) || bytes.Contains(owner, []byte(op.SourceID)) ||
		bytes.Contains(owner, []byte("accepted_at")) || bytes.Contains(owner, []byte("verified_at")) {
		t.Fatalf("owner feed leaked private binding or unsupported milestones: %s", owner)
	}
	var event struct {
		Snapshot *struct {
			Plugins map[string]json.RawMessage `json:"plugins"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(bytes.TrimPrefix(owner, []byte("data: "))), &event); err != nil || event.Snapshot == nil {
		t.Fatalf("workspace snapshot: %v, %s", err, owner)
	}
	var projection struct {
		Operations []networkOperation `json:"coordinator_operations"`
	}
	if err := json.Unmarshal(event.Snapshot.Plugins[networkPluginID], &projection); err != nil || len(projection.Operations) != 2 {
		t.Fatalf("restarted projection: %+v %v", projection, err)
	}
	for _, row := range projection.Operations {
		switch row.RunID {
		case coordinator.RunID:
			if row.State != "completed" || row.Receipts[0] != settled.Receipts[0] {
				t.Fatalf("settled evidence changed: %+v", row)
			}
		case second.RunID:
			if row.State != "delivery_unknown" || row.Receipts[0] != other.Receipts[0] {
				t.Fatalf("scoped public ID collided: %+v", row)
			}
		default:
			t.Fatalf("unexpected run in projection: %+v", row)
		}
	}
	for header, value := range map[string]string{"Authorization": "Bearer " + second.Token, deviceHeader: "remote-peer"} {
		r := httptest.NewRequest("GET", networkWorkspace, nil)
		r.Header.Set(header, value)
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, r)
		if w.Code != 403 || strings.Contains(w.Body.String(), op.OperationID) {
			t.Fatalf("untrusted workspace request %s: %d %s", header, w.Code, w.Body)
		}
	}
	for method, route := range map[string]string{"POST": path, "GET": networkWorkspace} {
		w := httptest.NewRecorder()
		new(hosted.Gateway).Handler(f.api).ServeHTTP(w, httptest.NewRequest(method, route, nil))
		if w.Code != 404 {
			t.Fatalf("hosted gateway exposes %s: %d", route, w.Code)
		}
	}
}

func TestNetworkCacheStartupDegradesAndRetries(t *testing.T) {
	document := func(value string, version int) []byte {
		raw, err := json.Marshal(pluginstate.Document{Format: 1, Plugin: networkPluginID,
			Section: "network.coordinator_operations", Version: version, Value: json.RawMessage(value)})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for _, tc := range []struct {
		name string
		raw  []byte
		dir  bool
	}{
		{name: "broken document", raw: []byte("{")},
		{name: "empty row", raw: document(`{"operations":[{}]}`, 1)},
		{name: "unparseable row", raw: document(`{"operations":[{"submitted_at":"broken"}]}`, 1)},
		{name: "newer version", raw: document(`{"operations":[]}`, 2)},
		{name: "unreadable path", raw: []byte("preserve me"), dir: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			worker := f.run()
			path := filepath.Join(f.dir, pluginstate.DirName, networkPluginID, "network.coordinator_operations.json")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			source := path
			if tc.dir {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				source = filepath.Join(path, "sentinel")
			}
			if err := os.WriteFile(source, tc.raw, 0o600); err != nil {
				t.Fatal(err)
			}
			var err error
			f.api, err = New(f.dir, f.p)
			if err != nil {
				t.Fatal(err)
			}
			health := httptest.NewRecorder()
			f.api.ServeHTTP(health, httptest.NewRequest("GET", "/v1/health", nil))
			if health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"status":"ok"`) {
				t.Fatalf("health = %d %s", health.Code, health.Body)
			}
			snapshot := func() string { return string(networkWorkspaceSnapshot(t, f.api)) }
			if got := snapshot(); !strings.Contains(got, `"commander.network":{"status":"degraded","retryable":true}`) {
				t.Fatalf("missing retryable Network degradation: %s", got)
			}
			now := time.Now().UTC()
			update := networkOperationUpdate{SourceID: strings.Repeat("a", 64), networkOperation: networkOperation{
				RunID: worker.RunID, WorkerID: worker.ID, OperationID: "recovered-cache",
				SubmittedAt: now, ObservedAt: now, State: "queued",
				Receipts: []networkOperationReceipt{{ID: strings.Repeat("b", 32), State: "pending"}},
			}}
			client := networkUnixTestClient(t, f.api)
			postNetworkOperation(t, client, update, http.StatusServiceUnavailable)
			if got, err := os.ReadFile(source); err != nil || !bytes.Equal(got, tc.raw) {
				t.Fatalf("failed read or retry rewrote source: %q %v", got, err)
			}
			if tc.dir {
				if err := os.RemoveAll(path); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, document(`{"operations":[]}`, 1), 0o600); err != nil {
				t.Fatal(err)
			}
			postNetworkOperation(t, client, update, http.StatusOK)
			if got := snapshot(); !strings.Contains(got, `"operation_id":"recovered-cache"`) || strings.Contains(got, `"status":"degraded"`) {
				t.Fatalf("Network did not recover in the same service: %s", got)
			}
		})
	}
}

func TestNetworkCacheValidatesRowIdentityAggregateAndOrder(t *testing.T) {
	now := time.Now().UTC()
	first := networkOperationUpdate{
		SourceID: strings.Repeat("a", 64),
		networkOperation: networkOperation{
			RunID: "run", WorkerID: "worker", OperationID: "first",
			SubmittedAt: now, ObservedAt: now, State: "queued",
			Receipts: []networkOperationReceipt{{ID: strings.Repeat("b", 32), State: "pending"}},
		},
	}
	second := first
	second.OperationID = "second"
	second.SubmittedAt = now.Add(-time.Second)
	duplicate := second
	duplicate.OperationID = first.OperationID
	wrongAggregate := first
	wrongAggregate.State = "completed"
	badObservation := first
	badObservation.ObservedAt = now.Add(-time.Second)
	badReceipts := first
	badReceipts.Receipts = []networkOperationReceipt{first.Receipts[0], first.Receipts[0]}

	for _, tc := range []struct {
		name string
		rows []networkOperationUpdate
	}{
		{"duplicate scoped identity", []networkOperationUpdate{first, duplicate}},
		{"aggregate disagrees with receipts", []networkOperationUpdate{wrongAggregate}},
		{"observed before submission", []networkOperationUpdate{badObservation}},
		{"duplicate receipt", []networkOperationUpdate{badReceipts}},
		{"rows out of order", []networkOperationUpdate{second, first}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if (networkOperationState{Operations: tc.rows}).valid() {
				t.Fatal("accepted invalid cache rows")
			}
		})
	}
	if !(networkOperationState{Operations: []networkOperationUpdate{first, second}}).valid() {
		t.Fatal("rejected valid cache rows")
	}
}

func TestNetworkCacheAllowsPersistedFutureObservation(t *testing.T) {
	f := newFixture(t)
	worker := f.run()
	now := time.Now().UTC()
	row := networkOperationUpdate{SourceID: strings.Repeat("a", 64), networkOperation: networkOperation{
		RunID: worker.RunID, WorkerID: worker.ID, OperationID: "persisted-before-clock-change",
		SubmittedAt: now.Add(time.Hour), ObservedAt: now.Add(time.Hour), State: "queued",
		Receipts: []networkOperationReceipt{{ID: strings.Repeat("b", 32), State: "pending"}},
	}}
	value, err := json.Marshal(networkOperationState{Operations: []networkOperationUpdate{row}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(pluginstate.Document{Format: 1, Plugin: networkPluginID,
		Section: "network.coordinator_operations", Version: 1, Value: value})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.dir, pluginstate.DirName, networkPluginID, "network.coordinator_operations.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	f.api, err = New(f.dir, f.p)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := networkWorkspaceSnapshot(t, f.api)
	if !bytes.Contains(snapshot, []byte(`"operation_id":"persisted-before-clock-change"`)) {
		t.Fatalf("persisted observation was not projected: %s", snapshot)
	}
	client := networkUnixTestClient(t, f.api)
	postNetworkOperation(t, client, row, http.StatusBadRequest)
	row.OperationID = "new-after-clock-change"
	row.SubmittedAt, row.ObservedAt = now, now
	postNetworkOperation(t, client, row, http.StatusOK)
}
