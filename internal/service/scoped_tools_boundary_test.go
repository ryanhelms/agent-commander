package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agentcommander/internal/toolregistry"
)

// This formatting check uses no filesystem and leaves the original status
// and message unchanged for reads.
func TestScopedToolPostDispatchErrorFormatting(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusServiceUnavailable, http.StatusTooManyRequests, http.StatusGatewayTimeout, http.StatusBadGateway} {
		for _, action := range []toolregistry.Action{toolregistry.Read, toolregistry.Write} {
			err := scopedToolPostDispatchError(action, status, "original")
			var apiErr *apiError
			if !errors.As(err, &apiErr) || apiErr.code != status {
				t.Fatalf("%s status %d: %v", action, status, err)
			}
			want := "original"
			if action == toolregistry.Write {
				want += "; the external write may already have occurred"
			}
			if apiErr.message != want {
				t.Fatalf("%s status %d: %q", action, status, apiErr.message)
			}
		}
	}
}

// Simulate a scope change specifically at the checks following the final
// grant refresh. The callback is the same scope provider used by the handler.
func TestScopedToolFinalScopeBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name      string
		action    toolregistry.Action
		failAt    int
		wantCalls int
		warning   bool
		discovery bool
	}{
		{"discovery", toolregistry.Read, 3, 0, false, true},
		{"read before dispatch", toolregistry.Read, 4, 0, false, false},
		{"read before delivery", toolregistry.Read, 6, 1, false, false},
		{"write before dispatch", toolregistry.Write, 5, 0, false, false},
		{"write before delivery", toolregistry.Write, 7, 1, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			grantEcho(t, dir, dir)
			calls := 0
			tool := echoTool()
			tool.Descriptor.Action = tc.action
			tool.Run = func(context.Context, toolregistry.Scope, map[string]any) (json.RawMessage, error) {
				calls++
				return json.RawMessage(`{"ok":true}`), nil
			}
			binding, err := newToolBinding(dir, ToolSource{Compiled: []toolregistry.Tool{tool}})
			if err != nil {
				t.Fatal(err)
			}
			binding.pin("worker")
			s := newSectionTestService(nil)
			s.tools = binding
			s.credentials.Tokens[digest("token")] = "worker"
			scope := toolregistry.Scope{RunID: "run", WorkerID: "worker", ProjectPath: dir}
			checks := 0
			s.scopedToolAccess = func(*http.Request, string) (toolregistry.Scope, error) {
				checks++
				if checks == tc.failAt {
					return toolregistry.Scope{}, denied()
				}
				return scope, nil
			}
			s.approveWrite = func(context.Context, toolregistry.Scope, *toolGeneration, toolregistry.Descriptor, map[string]any) (bool, ToolRefusal) {
				return true, ToolRefusal{}
			}
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"id":"acme.test.echo","version":1,"arguments":{}}`))
			req.Header.Set("Authorization", "Bearer token")
			response := httptest.NewRecorder()
			if tc.discovery {
				s.listScopedTools(response, req)
			} else {
				s.callScopedTool(response, req)
			}
			if response.Code != http.StatusForbidden || calls != tc.wantCalls || checks != tc.failAt {
				t.Fatalf("status=%d calls=%d scope checks=%d body=%s", response.Code, calls, checks, response.Body.String())
			}
			if got := strings.Contains(response.Body.String(), "may already have occurred"); got != tc.warning {
				t.Fatalf("warning=%v body=%s", got, response.Body.String())
			}
		})
	}
}

func TestScopedToolFailedConnectorWriteReportsUncertainty(t *testing.T) {
	for _, action := range []toolregistry.Action{toolregistry.Read, toolregistry.Write} {
		t.Run(string(action), func(t *testing.T) {
			dir := t.TempDir()
			grantEcho(t, dir, dir)
			tool := echoTool()
			tool.Descriptor.Action = action
			tool.Run = func(context.Context, toolregistry.Scope, map[string]any) (json.RawMessage, error) {
				return nil, toolregistry.ErrUnavailable
			}
			binding, err := newToolBinding(dir, ToolSource{Compiled: []toolregistry.Tool{tool}})
			if err != nil {
				t.Fatal(err)
			}
			binding.pin("worker")
			s := newSectionTestService(nil)
			s.tools = binding
			s.credentials.Tokens[digest("token")] = "worker"
			s.scopedToolAccess = func(*http.Request, string) (toolregistry.Scope, error) {
				return toolregistry.Scope{RunID: "run", WorkerID: "worker", ProjectPath: dir}, nil
			}
			s.approveWrite = func(context.Context, toolregistry.Scope, *toolGeneration, toolregistry.Descriptor, map[string]any) (bool, ToolRefusal) {
				return true, ToolRefusal{}
			}
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"id":"acme.test.echo","version":1,"arguments":{}}`))
			req.Header.Set("Authorization", "Bearer token")
			response := httptest.NewRecorder()
			s.callScopedTool(response, req)
			if response.Code != http.StatusServiceUnavailable {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if got := strings.Contains(response.Body.String(), "may already have occurred"); got != (action == toolregistry.Write) {
				t.Fatalf("warning=%v body=%s", got, response.Body.String())
			}
		})
	}
}

func TestScopedToolCancellationBeforeDispatch(t *testing.T) {
	dir := t.TempDir()
	grantEcho(t, dir, dir)
	calls := 0
	tool := echoTool()
	tool.Descriptor.Action = toolregistry.Write
	tool.Run = func(context.Context, toolregistry.Scope, map[string]any) (json.RawMessage, error) {
		calls++
		return json.RawMessage(`{"ok":true}`), nil
	}
	binding, err := newToolBinding(dir, ToolSource{Compiled: []toolregistry.Tool{tool}})
	if err != nil {
		t.Fatal(err)
	}
	binding.pin("worker")
	s := newSectionTestService(nil)
	s.tools = binding
	s.credentials.Tokens[digest("token")] = "worker"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	checks := 0
	s.scopedToolAccess = func(*http.Request, string) (toolregistry.Scope, error) {
		checks++
		if checks == 5 { // final scope check, immediately before dispatch
			cancel()
		}
		return toolregistry.Scope{RunID: "run", WorkerID: "worker", ProjectPath: dir}, nil
	}
	s.approveWrite = func(context.Context, toolregistry.Scope, *toolGeneration, toolregistry.Descriptor, map[string]any) (bool, ToolRefusal) {
		return true, ToolRefusal{}
	}
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", strings.NewReader(`{"id":"acme.test.echo","version":1,"arguments":{}}`))
	req.Header.Set("Authorization", "Bearer token")
	response := httptest.NewRecorder()
	s.callScopedTool(response, req)
	if checks != 5 || calls != 0 || response.Body.Len() != 0 {
		t.Fatalf("checks=%d calls=%d body=%s", checks, calls, response.Body.String())
	}
}
