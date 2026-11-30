package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"agentcommander/internal/localapi"
)

// A worker shell has AGENT_COMMANDER_TOKEN set, and health refuses workers.
// The probe must still see a running service.
func TestStartProbesHealthWithoutTheWorkerToken(t *testing.T) {
	t.Setenv("AGENT_COMMANDER_TOKEN", "worker-token")
	dir, err := os.MkdirTemp("/tmp", "ac-start")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Authorization"]; ok {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	// State is a path that cannot be created, so a failed probe cannot go on
	// to launch a service.
	paths := localapi.Paths{Socket: socket, State: filepath.Join(socket, "state")}
	if err := start(context.Background(), paths); err != nil {
		t.Fatal(err)
	}
}
