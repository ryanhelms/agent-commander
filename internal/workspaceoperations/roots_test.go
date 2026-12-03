package workspaceoperations

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/plugins"
	"github.com/google/jsonschema-go/jsonschema"
)

func TestRootDescriptorsRequireExplicitSetValue(t *testing.T) {
	for _, raw := range RootDescriptors() {
		var op plugins.Operation
		if err := json.Unmarshal(raw, &op); err != nil {
			t.Fatal(err)
		}
		var schema jsonschema.Schema
		if err := json.Unmarshal(op.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		resolved, err := schema.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		id := "workspace_id"
		if strings.Contains(op.ID, ".projects.") {
			id = "project_id"
		}
		set := strings.HasSuffix(op.ID, ".set")
		base := map[string]any{id: "id", "host": "host"}
		if set {
			if resolved.Validate(base) == nil {
				t.Errorf("%s accepted omitted root", op.ID)
			}
			base["root"] = nil
			if resolved.Validate(base) == nil {
				t.Errorf("%s accepted null root", op.ID)
			}
			base["root"] = ""
		}
		if err := resolved.Validate(base); err != nil {
			t.Errorf("%s rejected valid input: %v", op.ID, err)
		}
	}
}

func TestRootRequestRejectsInvalidIdentifiers(t *testing.T) {
	for _, tc := range []struct {
		resource RootResource
		id, host string
	}{{"unknown", "id", "host"}, {Workspace, "../id", "host"}, {Project, "id", "a/b"}, {Project, "", "host"}, {Workspace, "id", ""}} {
		if _, _, _, err := RootRequest(tc.resource, tc.id, tc.host, nil); err == nil {
			t.Errorf("accepted invalid request %+v", tc)
		}
	}
}

func TestCanceledRootSetMayAlreadyHaveReachedService(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-root-cancel-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	dispatched := make(chan struct{})
	release := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(dispatched)
		<-release
		_, _ = w.Write([]byte(`{}`))
	})}
	go func() { _ = server.Serve(l) }()
	t.Cleanup(func() { _ = server.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	root := "/fixture"
	done := make(chan error, 1)
	go func() { _, err := SetRoot(ctx, localapi.New(socket, ""), Workspace, "ws", "host", &root); done <- err }()
	select {
	case <-dispatched:
	case <-ctx.Done():
		close(release)
		t.Fatal("request did not reach the fixture")
	}
	cancel()
	err = <-done
	close(release)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("dispatched cancellation: %v", err)
	}
	// The server saw the request before cancellation; callers must not infer rollback or retry safety.
}

func TestRootOperationsRejectMissingContextOrClient(t *testing.T) {
	client := localapi.New(os.DevNull, "")
	empty := ""
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		client *localapi.Client
	}{
		{"nil context", nil, client},
		{"nil client", context.Background(), nil},
		{"both nil", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := GetRoot(tc.ctx, tc.client, Workspace, "ws", "host"); err == nil {
				t.Fatal("get accepted missing context or client")
			}
			if _, err := SetRoot(tc.ctx, tc.client, Workspace, "ws", "host", &empty); err == nil {
				t.Fatal("set accepted missing context or client")
			}
		})
	}
}
