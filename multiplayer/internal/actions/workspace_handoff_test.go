package actions

import (
	"errors"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestWorkspaceHandoffOwnerDecisionsReconcileReservations(t *testing.T) {
	var reads atomic.Int32
	socket := serveCommander(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		reads.Add(1)
		if req.Method != http.MethodGet {
			t.Errorf("owner decision sent unexpected %s", req.Method)
		}
		if filepath.Base(req.URL.Path) == "reserved" {
			_, _ = w.Write([]byte(`{"state":"queued"}`))
			return
		}
		http.NotFound(w, req)
	}))
	cfg := Config{StateDir: t.TempDir(), CommanderSocket: socket}
	for _, id := range []string{"reserved", "declined"} {
		if _, err := storeWorkspaceHandoff(cfg, workspaceHandoffRecord{
			ID: id, Peer: "sender", Resource: "inbox", Workspace: "workspace", Anchor: "anchor",
			Approval: "pending", ExpiresAt: time.Now().Add(time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if found, err := ResolveWorkspaceApproval(t.Context(), cfg, "reserved", false); !found || !errors.Is(err, ErrDenied) {
		t.Fatalf("Decline overrode a durable Commander reservation: found=%t, err=%v", found, err)
	}
	if found, err := ResolveWorkspaceApproval(t.Context(), cfg, "declined", false); !found || err != nil {
		t.Fatalf("Decline failed: found=%t, err=%v", found, err)
	}
	client, err := commanderClient(socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	// A scan with the old ID must reload the archive before calling Commander.
	if processWorkspaceHandoff(t.Context(), cfg, client, "declined", nil) {
		t.Fatal("archived row held up the workspace")
	}
	if n := reads.Load(); n != 2 {
		t.Fatalf("stale scheduler made a Commander call after Decline: %d reads", n)
	}
	record, _, err := loadWorkspaceHandoff(cfg, "declined")
	if err != nil || record.Observation.State != "declined" {
		t.Fatalf("stale scheduler lost Decline: state=%s, err=%v", record.Observation.State, err)
	}
}
