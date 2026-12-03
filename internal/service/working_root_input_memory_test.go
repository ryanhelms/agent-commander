package service

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkingRootInputUnicodeAndAmbiguityInMemory(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     []byte
		absolute bool
		want     string
		valid    bool
	}{
		{"absolute valid Unicode", []byte(`{"root":"/work/\ufffd/\ud83d\ude80"}`), true, "/work/\ufffd/\U0001f680", true},
		{"relative valid", []byte(`{"root":"sub/../repo"}`), false, "repo", true},
		{"explicit clear", []byte(`{"root":""}`), true, "", true},
		{"legacy mixed case", []byte(`{"ROOT":"/work"}`), true, "/work", true},
		{"unrelated case-distinct keys", []byte(`{"root":"/work","extra":{"Readme":1,"README":2}}`), true, "/work", true},
		{"missing", []byte(`{}`), true, "", false},
		{"null", []byte(`{"root":null}`), true, "", false},
		{"invalid UTF-8", append([]byte(`{"root":"/work/`), append([]byte{0xff}, []byte(`"}`)...)...), true, "", false},
		{"unpaired surrogate", []byte(`{"root":"/work/\ud800"}`), true, "", false},
		{"duplicate root", []byte(`{"root":"/first","root":"/second"}`), true, "", false},
		{"escaped duplicate root", []byte(`{"root":"/first","\u0072oot":"/second"}`), true, "", false},
		{"case alias root", []byte(`{"root":"/first","ROOT":"/second"}`), true, "", false},
		{"trailing document", []byte(`{"root":"/work"} {}`), true, "", false},
		{"workspace requires absolute", []byte(`{"root":"repo"}`), true, "", false},
		{"relative traversal", []byte(`{"root":"../repo"}`), false, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "http://service/", nil)
			req = req.WithContext(context.WithValue(req.Context(), bodyKey{}, tc.body))
			got, err := rootInput(req, tc.absolute)
			if (err == nil) != tc.valid || (err == nil && got != tc.want) {
				t.Fatalf("rootInput = %q, %v; want %q, valid=%t", got, err, tc.want, tc.valid)
			}
		})
	}
}

func TestWorkingRootInputAtRequestLimitInMemory(t *testing.T) {
	const prefix = `{"root":"/work"}`
	body := []byte(prefix + strings.Repeat(" ", (1<<20)-len(prefix)))
	req := httptest.NewRequest(http.MethodPost, "http://service/", nil)
	req = req.WithContext(context.WithValue(req.Context(), bodyKey{}, body))
	if root, err := rootInput(req, true); err != nil || root != "/work" {
		t.Fatalf("valid body at request limit: %q, %v", root, err)
	}
}

func TestWorkingRootInvalidInputRouteDoesNotMutateInMemory(t *testing.T) {
	s := newSectionTestService(nil)
	state := stateOwner[workspacesState](&s.state)
	state.Personal = &LocalWorkspace{ID: "workspace", Name: "Personal"}
	state.WorkspaceRoots = map[string]map[string]string{"workspace": {"host": "/original"}}
	s.agentsState().Projects = []*Project{{ID: "project", WorkspaceID: "workspace"}}
	state.ProjectRoots = map[string]map[string]string{"project": {"host": "original"}}
	mux := newRouteMux()
	s.registerWorkspaceRoutes(mux, &operationRoutes{})
	for _, path := range []string{"/v1/workspaces/workspace/roots/host", "/v1/projects/project/roots/host"} {
		for _, body := range [][]byte{
			[]byte(`{"root":"/new","ROOT":"/other"}`),
			[]byte(`{"root":"/new/\ud800"}`),
		} {
			req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, req)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("invalid input returned %d for %s", response.Code, path)
			}
		}
	}
	if state.WorkspaceRoots["workspace"]["host"] != "/original" || state.ProjectRoots["project"]["host"] != "original" {
		t.Fatal("invalid root input changed state")
	}
}
