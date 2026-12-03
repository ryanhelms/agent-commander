//go:build commander_inmemory_test

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"

	"agentcommander/internal/localapi"
	"agentcommander/internal/service"
)

// This composes the registered CLI builder, the actual local API client and
// registered service routes over net.Pipe. The service preparation is a
// synthetic in-memory fixture; no filesystem, socket, or authority is proved.
func TestProjectOpenRegisteredTransportMemory(t *testing.T) {
	const projectPath = "/synthetic/project-\ufffd"
	handler, snapshot := service.ProjectOpenMemoryFixtureForTest()
	before, err := snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	checked := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost || r.URL.RequestURI() != "/v1/projects" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected project request: %s %s", r.Method, r.URL.RequestURI())
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read synthetic request: %v", err)
			http.Error(w, "invalid fixture request", http.StatusBadRequest)
			return
		}
		var input struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(raw, &input); err != nil || input.Path != projectPath {
			t.Errorf("project request path did not preserve U+FFFD: %v", err)
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		handler.ServeHTTP(w, r)
	})
	client := localapi.NewMemoryClientForTest(checked, "")
	command, ok := findCommand("project")
	if !ok || command.call == nil {
		t.Fatal("registered project command is unavailable")
	}

	invalid := string(append([]byte("/synthetic/project-"), 0xff))
	call, err := command.call([]string{"project", "open", invalid})
	if err == nil || !reflect.DeepEqual(call, apiCall{}) || requests.Load() != 0 {
		t.Fatal("invalid UTF-8 argument was not rejected before dispatch")
	}

	call, err = command.call([]string{"project", "open", projectPath})
	if err != nil {
		t.Fatal(err)
	}
	result, err := executeAPICall(context.Background(), client, call)
	if err != nil || requests.Load() != 1 {
		t.Fatalf("registered project request failed: calls=%d err=%v", requests.Load(), err)
	}
	var project struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(result, &project); err != nil || project.ID != "p-existing" || project.Path != projectPath {
		t.Fatalf("existing synthetic project did not round trip: %v", err)
	}
	after, err := snapshot()
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("project read changed synthetic state: %v", err)
	}
}
