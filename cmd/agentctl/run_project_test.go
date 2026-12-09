package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// This matches the payload used by the service's in-memory registered-route
// replay test. The tests do not share a transport or start a service.
func TestProjectRunSerializedRequest(t *testing.T) {
	call, err := projectCommand.call([]string{"project", "run", "p-selected", "Plan"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(call.input)
	if err != nil || call.method != http.MethodPost || call.path != "/v1/runs" ||
		string(raw) != `{"client":"claude","project_id":"p-selected","task":"Plan"}` {
		t.Fatalf("unexpected request %s %s %s: %v", call.method, call.path, raw, err)
	}
}

// These command-parser tests do not start a service or create files.
func TestRunProjectCommand(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want map[string]string
		open bool
	}{
		{"project", []string{"project", "run", "p-123", "Inspect", "--open"}, map[string]string{
			"project_id": "p-123", "task": "Inspect --open", "client": "claude",
		}, false},
		{"project with client and open", []string{"project", "run", "--client", "codex", "--open", "p-123", "Inspect"}, map[string]string{
			"project_id": "p-123", "task": "Inspect", "client": "codex",
		}, true},
		{"open then client", []string{"project", "run", "--open", "--client", "codex", "p-123", "--client", "literal"}, map[string]string{
			"project_id": "p-123", "task": "--client literal", "client": "codex",
		}, true},
		{"valid replacement character", []string{"project", "run", "p-\ufffd", "Inspect"}, map[string]string{
			"project_id": "p-\ufffd", "task": "Inspect", "client": "claude",
		}, false},
		{"valid replacement in client and task", []string{"project", "run", "--client", "c-\ufffd", "p-123", "task-\ufffd"}, map[string]string{
			"project_id": "p-123", "task": "task-\ufffd", "client": "c-\ufffd",
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			call, err := projectCommand.call(tc.args)
			if err != nil || call.method != http.MethodPost || call.path != "/v1/runs" ||
				!reflect.DeepEqual(call.input, tc.want) || (call.open != nil) != tc.open {
				t.Fatalf("unexpected call %+v, error %v", call, err)
			}
		})
	}
}

func TestRunProjectRejectsInvalidIdentifiersAndMissingTask(t *testing.T) {
	for _, args := range [][]string{
		{"project", "run"}, {"project", "run", "p-123"},
		{"project", "run", "", "task"}, {"project", "run", "../other", "task"},
		{"project", "run", "p-123\n", "task"}, {"project", "run", " p-123", "task"},
		{"project", "run", string([]byte{'p', '-', 0xff}), "task"},
		{"project", "run", "--client", string([]byte{'c', '-', 0xff}), "p-123", "task"},
		{"project", "run", "p-123", string([]byte{'t', '-', 0xff})},
		{"project", "run", "--open", "--open", "p-123", "task"},
		{"project", "run", "--client", "--open", "p-123", "task"},
		{"project", "run", "--client", "codex", "--client", "codex", "p-123", "task"},
	} {
		if _, err := projectCommand.call(args); err == nil {
			t.Errorf("accepted invalid project launch arguments %q", args)
		}
	}
}

func TestRunWorkingDirectoryCommandRemainsAvailable(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	call, err := runCommand.call([]string{"run", "--cwd", "Plan"})
	want := map[string]string{"project": filepath.Base(dir), "path": dir, "task": "Plan", "client": "claude"}
	if err != nil || call.method != http.MethodPost || call.path != "/v1/runs" || !reflect.DeepEqual(call.input, want) {
		t.Fatalf("unexpected working-directory call %+v, error %v", call, err)
	}
}
