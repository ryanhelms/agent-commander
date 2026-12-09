//go:build commander_inmemory_test

package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"agentcommander/internal/localapi"
	"agentcommander/internal/service"
)

// This uses the registered CLI builders and real local API client with a fake
// in-memory HTTP peer. It does not run a CLI process or an old service binary.
func TestScopedListResponseTransportMemory(t *testing.T) {
	for _, tc := range []struct {
		name, path, oldBody, newBody, selected string
		args                                   []string
	}{
		{"runs", "/v1/runs?project_id=p%2Bone", `{"runs":[{"id":"other","project_id":"p-other"}]}`, `{"applied_filter":{"project_id":"p+one"},"runs":[{"id":"wanted","project_id":"p+one"}]}`, `"id":"r-wanted"`, []string{"list", "--project", "p+one"}},
		{"projects", "/v1/projects?workspace_id=w%2Bone", `{"projects":[{"id":"other","workspace_id":"w-other"}]}`, `{"applied_filter":{"workspace_id":"w+one"},"projects":[{"id":"wanted","workspace_id":"w+one"}]}`, `"id":"p+one"`, []string{"project", "list", "--workspace", "w+one"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd, ok := findCommand(tc.args[0])
			if !ok {
				t.Fatal("registered command missing")
			}
			call, err := cmd.call(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			for _, body := range []string{tc.oldBody, tc.newBody} {
				count := 0
				handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					count++
					if r.Method != http.MethodGet || r.URL.RequestURI() != tc.path {
						t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
					}
					_, _ = io.WriteString(w, body)
				})
				result, err := executeAPICall(context.Background(), localapi.NewMemoryClientForTest(handler, ""), call)
				if count != 1 {
					t.Fatalf("sent %d requests", count)
				}
				if body == tc.oldBody {
					if result != nil || err == nil || strings.Contains(err.Error(), "other") {
						t.Fatalf("old-style response was not withheld: result=%q err=%v", result, err)
					}
				} else if err != nil || string(result) != body {
					t.Fatalf("acknowledged response changed or failed: %q %v", result, err)
				}
			}
			result, err := executeAPICall(context.Background(), localapi.NewMemoryClientForTest(service.ScopedListMemoryHandlerForTest(), ""), call)
			if err != nil || !strings.Contains(string(result), `"applied_filter"`) || !strings.Contains(string(result), tc.selected) || strings.Contains(string(result), "other") {
				t.Fatalf("registered service response did not pass the CLI check: %q %v", result, err)
			}
		})
	}
}
