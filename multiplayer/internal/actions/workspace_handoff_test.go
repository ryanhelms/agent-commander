package actions

import (
	"bytes"
	"context"
	"encoding/json"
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

func TestWorkspaceReanchorPreservesPendingDeliveriesAndReceipts(t *testing.T) {
	_, fixture, _ := repoFixture(t)
	root := filepath.Dir(fixture.Target)
	for name, origin := range map[string]string{
		"next":  "https://github.com/studio/fixture.git",
		"other": "https://github.com/studio/other.git",
	} {
		runGit(t, root, "init", name)
		runGit(t, filepath.Join(root, name), "remote", "add", "origin", origin)
	}
	var scheduled atomic.Value
	socket := serveCommander(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		id := filepath.Base(req.URL.Path)
		if req.Method == http.MethodGet && filepath.Dir(req.URL.Path) == "/v1/runs" {
			if req.URL.Query().Get("view") != "workspace-anchor" {
				t.Error("anchor resolution requested the full run")
				http.Error(w, "full transcript", http.StatusRequestEntityTooLarge)
				return
			}
			path, status, client, destination := filepath.Join(root, id), "running", "codex", ""
			switch id {
			case "old":
				path, status = fixture.Target, "completed"
			case "wrong-harness":
				path, client = filepath.Join(root, "next"), "claude"
			case "stopped":
				path, status = filepath.Join(root, "next"), "stopped"
			case "other-workspace":
				path, destination = filepath.Join(root, "next"), "elsewhere"
			}
			_ = json.NewEncoder(w).Encode(commanderRun{ID: id, Path: path, Client: client, Status: status, Coordinator: "coordinator", WorkspaceDestination: destination})
			return
		}
		if req.Method == http.MethodPost && id == "pending" {
			var in struct{ Anchor string }
			if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
				t.Errorf("read workspace handoff: %v", err)
			}
			scheduled.Store(in.Anchor)
			_, _ = w.Write([]byte(`{"state":"verified"}`))
			return
		}
		http.NotFound(w, req)
	}))
	r := Resource{ID: "inbox", Kind: "agent", Name: "Workspace", Workspace: "workspace", Target: "old"}
	cfg := Config{StateDir: t.TempDir(), CommanderSocket: socket, Resources: []Resource{r}}
	deadline := time.Now().UTC().Add(time.Hour)
	for _, a := range []string{"agent.handoff", "agent.status", "agent.result"} {
		cfg.Grants = append(cfg.Grants, Grant{Peer: "sender", Resource: r.ID, Action: a, Approval: "ask", ExpiresAt: deadline})
	}
	req := Request{ID: "pending", Peer: "sender", Resource: r.ID, Action: "agent.handoff",
		Deadline: deadline, Payload: json.RawMessage(`{"title":"Check","task":"Check the build."}`)}
	first, err := Execute(t.Context(), cfg, req)
	if err != nil {
		t.Fatal(err)
	}
	interrupted := req
	interrupted.ID = "crashed-before-delivery"
	interrupted.Payload = json.RawMessage(`{"task":"Check the build.","title":"Check"}`)
	dir := receiptDir(cfg)
	reservation := filepath.Join(dir, receiptID(interrupted.Peer, interrupted.ID)+".json")
	if _, fresh, err := reserve(dir, reservation, actionReceiptDigest(interrupted, r, r.Target), cfg.Grants[0]); err != nil || !fresh {
		t.Fatalf("could not create a receipt before delivery: %t, %v", fresh, err)
	}
	for _, invalid := range []string{"other", "wrong-harness", "stopped", "other-workspace"} {
		if _, err := ReanchorWorkspaceResource(t.Context(), socket, r, invalid); err == nil {
			t.Fatalf("accepted anchor %s", invalid)
		}
	}
	updated, err := ReanchorWorkspaceResource(t.Context(), socket, r, "next")
	if err != nil || updated.Target != "next" || updated.WorkspaceAnchors != "old" ||
		updated.ID != r.ID || updated.Workspace != r.Workspace || updated.AutoStart != r.AutoStart {
		t.Fatalf("resource was not rebound with its prior anchor intact: %+v, %v", updated, err)
	}
	cfg.Resources[0] = updated
	if replay, err := Execute(t.Context(), cfg, req); err != nil || !bytes.Equal(replay, first) {
		t.Fatalf("rebind changed the acknowledged delivery receipt: %s, %v", replay, err)
	}
	changed := req
	changed.Payload = json.RawMessage(`{"title":"Different","task":"Check the build."}`)
	if _, err := Execute(t.Context(), cfg, changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("rebind allowed an old request ID to change its intent: %v", err)
	}
	if _, err := Execute(t.Context(), cfg, interrupted); err != nil {
		t.Fatalf("cannot recover a delivery reserved before the rebind: %v", err)
	}
	recovered, _, err := loadWorkspaceHandoff(cfg, interrupted.ID)
	if err != nil || recovered.Anchor != r.Target {
		t.Fatalf("interrupted delivery recovered with the wrong anchor: %+v, %v", recovered, err)
	}
	next := req
	next.ID = "new-delivery"
	if _, err := Execute(t.Context(), cfg, next); err != nil {
		t.Fatal(err)
	}
	newRecord, _, err := loadWorkspaceHandoff(cfg, next.ID)
	if err != nil || newRecord.Anchor != "next" {
		t.Fatalf("new work does not use the replacement anchor: %+v, %v", newRecord, err)
	}
	if found, err := ResolveWorkspaceApproval(t.Context(), cfg, req.ID, true); err != nil || !found {
		t.Fatalf("original pending handoff lost its owner approval: %t, %v", found, err)
	}
	ProcessWorkspaceHandoffs(t.Context(), cfg, func(context.Context, string) (bool, error) { return true, nil })
	if got := scheduled.Load(); got != "old" {
		t.Fatalf("old delivery scheduled against %v instead of its pinned anchor", got)
	}
	for _, verb := range []string{"agent.status", "agent.result"} {
		status, err := Execute(t.Context(), cfg, Request{ID: verb, Peer: "sender", Resource: r.ID,
			Action: verb, Payload: json.RawMessage(`{"run":"pending"}`)})
		if err != nil || !bytes.Contains(status, []byte(`"state":"verified"`)) {
			t.Fatalf("%s lost the old handoff result: %s, %v", verb, status, err)
		}
	}
}
