package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentcommander/internal/localapi"
	"agentcommander/internal/workspaceoperations"
	"github.com/google/jsonschema-go/jsonschema"
)

func TestRootOperationBindingsAndAdmission(t *testing.T) {
	f := newFixture(t)
	var project Project
	if err := json.Unmarshal(f.call("POST", "/v1/projects", "", map[string]string{"path": t.TempDir()}, http.StatusCreated, ""), &project); err != nil {
		t.Fatal(err)
	}
	worker := f.run()
	bindings, problems := OperationBindings(f.api)
	if len(problems) != 0 {
		t.Fatalf("operation problems: %v", problems)
	}
	cases := []struct {
		id, route, path string
		set             bool
	}{
		{workspaceoperations.WorkspaceRootGetID, workspaceoperations.WorkspaceRootGetRoute, "/v1/workspaces/" + project.WorkspaceID + "/roots/mac", false},
		{workspaceoperations.WorkspaceRootSetID, workspaceoperations.WorkspaceRootSetRoute, "/v1/workspaces/" + project.WorkspaceID + "/roots/mac", true},
		{workspaceoperations.ProjectRootGetID, workspaceoperations.ProjectRootGetRoute, "/v1/projects/" + project.ID + "/roots/mac", false},
		{workspaceoperations.ProjectRootSetID, workspaceoperations.ProjectRootSetRoute, "/v1/projects/" + project.ID + "/roots/mac", true},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			i := slices.IndexFunc(bindings, func(b OperationBinding) bool { return b.Operation.ID == tc.id })
			if i < 0 {
				t.Fatal("missing operation")
			}
			b := bindings[i]
			if b.Owner != workspacesPluginID || b.Route != tc.route || b.Operation.Version != workspaceoperations.RootVersion || b.Operation.Retry != "none" || b.Operation.Progress != "none" {
				t.Fatalf("wrong binding: %+v", b)
			}
			if strings.Contains(string(b.Operation.InputSchema), f.dir) || strings.Contains(string(b.Operation.ResultSchema), f.dir) {
				t.Fatal("descriptor exposed a physical path")
			}
			if !slices.ContainsFunc(Routes(f.api), func(r Route) bool {
				return r.Pattern == tc.route && slices.Equal(r.Classes, []AuthClass{ClassOwner}) && !r.Hosted
			}) {
				t.Fatal("route is not owner-only and non-hosted")
			}
			if admit(ownerOnly, false, false, true, false) == nil {
				t.Fatal("hosted client admitted")
			}
			method := http.MethodGet
			body := ""
			if tc.set {
				method, body = http.MethodPost, `{"root":"/private/fixture"}`
			}
			for _, headers := range []http.Header{{"Authorization": {"Bearer " + worker.Token}}, {deviceHeader: {"peer"}}} {
				r := httptest.NewRequest(method, tc.path, strings.NewReader(body))
				r.Header = headers
				w := httptest.NewRecorder()
				f.api.ServeHTTP(w, r)
				if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "/private/fixture") {
					t.Fatalf("restricted caller response: %d %s", w.Code, w.Body.String())
				}
			}
			var input any
			if tc.set {
				input = map[string]string{"root": "/private/fixture"}
			}
			data := f.call(method, tc.path, "", input, http.StatusOK, "")
			var value any
			if err := json.Unmarshal(data, &value); err != nil {
				t.Fatal(err)
			}
			var schema jsonschema.Schema
			if err := json.Unmarshal(b.Operation.ResultSchema, &schema); err != nil {
				t.Fatal(err)
			}
			resolved, err := schema.Resolve(nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := resolved.Validate(value); err != nil {
				t.Fatalf("actual owner response violates schema: %v", err)
			}
		})
	}
}

func TestRootOperationAdapterOwnerInheritanceAndCancellation(t *testing.T) {
	f := newFixture(t)
	var project Project
	if err := json.Unmarshal(f.call("POST", "/v1/projects", "", map[string]string{"path": t.TempDir()}, http.StatusCreated, ""), &project); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "ac-root-op-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: f.api}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	client := localapi.New(socket, "")
	get := func(resource workspaceoperations.RootResource, id, host string) workingRoot {
		t.Helper()
		data, err := workspaceoperations.GetRoot(t.Context(), client, resource, id, host)
		if err != nil {
			t.Fatal(err)
		}
		var root workingRoot
		if err := json.Unmarshal(data, &root); err != nil {
			t.Fatal(err)
		}
		return root
	}
	set := func(resource workspaceoperations.RootResource, id, host, root string) {
		t.Helper()
		if _, err := workspaceoperations.SetRoot(t.Context(), client, resource, id, host, &root); err != nil {
			t.Fatal(err)
		}
	}
	set(workspaceoperations.Workspace, project.WorkspaceID, "mac", "/workspace")
	if got := get(workspaceoperations.Project, project.ID, "mac"); got.Source != "inherited" || got.ResolvedRoot != "/workspace" {
		t.Fatalf("inheritance: %+v", got)
	}
	set(workspaceoperations.Project, project.ID, "mac", "child")
	if got := get(workspaceoperations.Project, project.ID, "mac"); got.Source != "overridden" || got.ConfiguredRoot != "child" || got.ResolvedRoot != "/workspace/child" {
		t.Fatalf("relative override: %+v", got)
	}
	set(workspaceoperations.Project, project.ID, "other", "/override")
	if got := get(workspaceoperations.Project, project.ID, "other"); got.Source != "overridden" || got.ResolvedRoot != "/override" {
		t.Fatalf("absolute override: %+v", got)
	}
	if _, err := workspaceoperations.SetRoot(t.Context(), client, workspaceoperations.Project, project.ID, "mac", nil); err == nil {
		t.Fatal("missing root accepted")
	}
	f.call("POST", "/v1/projects/"+project.ID+"/roots/mac", "", map[string]any{"root": nil}, http.StatusBadRequest, "")
	if got := get(workspaceoperations.Project, project.ID, "mac"); got.ResolvedRoot != "/workspace/child" {
		t.Fatalf("missing input changed root: %+v", got)
	}
	set(workspaceoperations.Project, project.ID, "mac", "")
	if got := get(workspaceoperations.Project, project.ID, "mac"); got.Source != "inherited" || got.ResolvedRoot != "/workspace" {
		t.Fatalf("clear override: %+v", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := workspaceoperations.GetRoot(ctx, client, workspaceoperations.Project, project.ID, "mac"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled get: %v", err)
	}
	root := "/new"
	if _, err := workspaceoperations.SetRoot(ctx, client, workspaceoperations.Project, project.ID, "mac", &root); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled set: %v", err)
	}
}
