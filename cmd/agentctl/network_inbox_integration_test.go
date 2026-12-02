package main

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
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/service"
)

// The disposable device fixture forwards its attestation to the real service.
// Device inbox wake/cursor behavior is covered by multiplayer actions tests.
func TestNetworkInboxServiceAttestationAndCancellation(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires disposable Unix socket")
	}
	dir, err := os.MkdirTemp("/tmp", "ac-inbox-auth-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	starts := make(captureLaunch, 4)
	api, err := service.New(dir, starts)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, token string, in any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(in)
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		return w
	}
	if w := request("POST", "/v1/runs", "", map[string]string{"path": dir, "task": "inbox", "client": "codex"}); w.Code != 201 {
		t.Fatalf("create: %s", w.Body.String())
	}
	var coordinator service.LaunchSpec
	select {
	case coordinator = <-starts:
	case <-time.After(5 * time.Second):
		t.Fatal("missing launch")
	}
	if w := request("POST", "/v1/runs/"+coordinator.RunID+"/workers", coordinator.Token, map[string]string{"name": "child", "task": "test"}); w.Code != 201 {
		t.Fatalf("delegate: %s", w.Body.String())
	}
	var child service.LaunchSpec
	select {
	case child = <-starts:
	case <-time.After(5 * time.Second):
		t.Fatal("missing child")
	}
	socket := filepath.Join(dir, "network.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var admitted atomic.Int32
	entered := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/coordinator/inbox" {
			http.Error(w, "bad route", 404)
			return
		}
		proof := httptest.NewRequest("GET", "/v1/network/coordinator", nil)
		for _, h := range []string{"Authorization", "X-Commander-Run", "X-Commander-Worker"} {
			proof.Header[h] = r.Header.Values(h)
		}
		result := httptest.NewRecorder()
		api.ServeHTTP(result, proof)
		if result.Code != 200 {
			http.Error(w, `{"error":"invalid caller"}`, 403)
			return
		}
		var in networkInboxQuery
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			http.Error(w, "invalid", 400)
			return
		}
		admitted.Add(1)
		if in.WaitSeconds == 10 {
			entered <- struct{}{}
			<-r.Context().Done()
			cancelled <- struct{}{}
			return
		}
		_, _ = io.WriteString(w, `{"ok":true,"data":{"messages":[],"truncated":false}}`)
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	for k, v := range map[string]string{"AGENT_COMMANDER_ROLE": "coordinator", "AGENT_COMMANDER_RUN_ID": coordinator.RunID, "AGENT_COMMANDER_WORKER_ID": coordinator.ID, "AGENT_COMMANDER_TOKEN": coordinator.Token, "COMMANDER_NETWORK_SOCKET": socket} {
		t.Setenv(k, v)
	}
	cmd, ok := findCommand("network-inbox")
	if !ok {
		t.Fatal("not registered")
	}
	for _, tc := range []struct{ run, worker, token string }{
		{coordinator.RunID, coordinator.ID, "wrong"},
		{coordinator.RunID, coordinator.ID, child.Token},
		{coordinator.RunID, child.ID, child.Token},
		{"other-run", coordinator.ID, coordinator.Token},
	} {
		t.Setenv("AGENT_COMMANDER_RUN_ID", tc.run)
		t.Setenv("AGENT_COMMANDER_WORKER_ID", tc.worker)
		t.Setenv("AGENT_COMMANDER_TOKEN", tc.token)
		before := admitted.Load()
		if err := cmd.run(t.Context(), commandEnv{}, []string{"network-inbox"}); err == nil || !strings.Contains(err.Error(), "403") || admitted.Load() != before {
			t.Fatalf("unexpected admission: %v", err)
		}
	}
	t.Setenv("AGENT_COMMANDER_RUN_ID", coordinator.RunID)
	t.Setenv("AGENT_COMMANDER_WORKER_ID", coordinator.ID)
	t.Setenv("AGENT_COMMANDER_TOKEN", coordinator.Token)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- cmd.run(ctx, commandEnv{}, []string{"network-inbox", "--wait-seconds", "10"}) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not arrive")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancellation returned success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("command did not cancel")
	}
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("device request was not cancelled")
	}
	if w := request("POST", "/v1/workers/"+coordinator.ID+"/state", coordinator.Token, map[string]string{"state": "completed"}); w.Code != 200 {
		t.Fatalf("end: %s", w.Body.String())
	}
	before := admitted.Load()
	if err := cmd.run(t.Context(), commandEnv{}, []string{"network-inbox"}); err == nil || admitted.Load() != before {
		t.Fatalf("ended coordinator admitted: %v", err)
	}
}
