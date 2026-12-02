package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"agentcommander/internal/agentsoperations"
	"agentcommander/internal/localapi"
)

// The typed adapter is fixed to this existing route. Its identifier is
// compared with the real registered contribution, not used as authority.
func TestDelegationAdapterUsesVerifiedServiceRoute(t *testing.T) {
	f := newFixture(t)
	bindings, problems := OperationBindings(f.api)
	if len(problems) != 0 || !slices.ContainsFunc(bindings, func(b OperationBinding) bool {
		return b.Owner == agentsPluginID && b.Operation.ID == agentsoperations.DelegateID &&
			b.Operation.Version == agentsoperations.DelegateVersion && b.Route == agentsoperations.DelegateRoute
	}) {
		t.Fatalf("adapter operation lacks its registered route: %+v; %v", bindings, problems)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-op-adapter-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: f.api}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	parent := f.run()
	sibling := f.delegate(parent, "sibling")
	path := "/v1/runs/" + parent.RunID
	input := agentsoperations.DelegateInput{Name: "reader", Task: "literal $HOME\n`task`", Client: "codex", Host: "localhost", Kind: "review", Key: "same-retry"}
	invoke := func(token, runPath, parentID string, in agentsoperations.DelegateInput) (Worker, error) {
		t.Helper()
		raw, err := agentsoperations.Delegate(ctx, localapi.New(socket, token), runPath, parentID, in)
		var worker Worker
		if err == nil {
			err = json.Unmarshal(raw, &worker)
		}
		return worker, err
	}
	first, err := invoke(parent.Token, path, parent.ID, input)
	if err != nil || first.ID == "" || first.ParentID != parent.ID || first.Task != input.Task || first.Client != input.Client || first.Host != input.Host {
		t.Fatalf("delegation changed the request or receipt: %+v (%v)", first, err)
	}
	launched := f.launched()
	if launched.ID != first.ID || launched.Task != input.Task || launched.Client != input.Client || launched.Host != input.Host {
		t.Fatalf("wrong worker launched: %+v", launched)
	}
	retry, err := invoke(parent.Token, path, parent.ID, input)
	if err != nil || retry.ID != first.ID {
		t.Fatalf("retry changed the receipt: %+v (%v)", retry, err)
	}
	changed := input
	changed.Task = "different task"
	assertStatus := func(err error, want int) {
		t.Helper()
		var response *localapi.ResponseError
		if !errors.As(err, &response) || response.StatusCode != want {
			t.Fatalf("got error %v, want HTTP %d", err, want)
		}
	}
	_, err = invoke(parent.Token, path, parent.ID, changed)
	assertStatus(err, http.StatusConflict)
	_, err = invoke("invalid-token", path, parent.ID, input)
	assertStatus(err, http.StatusUnauthorized)
	_, err = invoke(sibling.Token, path, parent.ID, input)
	assertStatus(err, http.StatusForbidden)
	_, err = invoke(parent.Token, "/v1/runs/missing", parent.ID, input)
	assertStatus(err, http.StatusNotFound)
	owner, err := invoke("", path, parent.ID, input)
	if err != nil || owner.ID == "" || owner.ID == first.ID {
		t.Fatalf("owner receipt was not separate: %+v (%v)", owner, err)
	}
	if launched := f.launched(); launched.ID != owner.ID {
		t.Fatalf("owner launch differs from receipt: %+v", launched)
	}
	ownerRetry, err := invoke("", path, parent.ID, input)
	if err != nil || ownerRetry.ID != owner.ID {
		t.Fatalf("owner retry changed receipt: %+v (%v)", ownerRetry, err)
	}
}
