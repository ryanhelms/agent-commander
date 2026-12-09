package main

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Invalid inputs use a deliberately nonexistent synthetic path. A PathError
// would show that the command attempted directory inspection first. These
// tests do not start a CLI, make API calls, or open a service.
func TestRunInputUTF8RejectsBeforeDispatch(t *testing.T) {
	command, ok := findCommand("run")
	if !ok || command.call == nil {
		t.Fatal("registered run command is unavailable")
	}
	const missing = "/commander-synthetic-no-such-directory"
	invalid := "synthetic-private-" + string([]byte{0xff})
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"absolute directory", []string{"run", missing + invalid, "task"}},
		{"client", []string{"run", "--client", invalid, missing, "task"}},
		{"first task", []string{"run", missing, invalid}},
		{"later task", []string{"run", missing, "first", invalid}},
		{"open and client", []string{"run", "--open", "--client", invalid, missing, "task"}},
		{"client and open", []string{"run", "--client", "claude", "--open", missing, invalid}},
		{"cwd task", []string{"run", "--cwd", invalid}},
		{"command name", []string{invalid, missing, "task"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call, err := command.call(tc.args)
			if !errors.Is(err, errInvalidArgs) || !reflect.DeepEqual(call, apiCall{}) {
				t.Fatalf("invalid UTF-8 was not rejected before a call was built: %v", err)
			}
			if strings.Contains(err.Error(), "synthetic-private") || strings.Contains(err.Error(), missing) {
				t.Fatal("invalid input was reflected in the error")
			}
		})
	}
}

// Only synthetic test-owned directories are used to exercise accepted legacy
// grammar. t.TempDir removes them after the test.
func TestRunInputUTF8AcceptsReplacementCharacter(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "project-\ufffd")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	command, ok := findCommand("run")
	if !ok || command.call == nil {
		t.Fatal("registered run command is unavailable")
	}
	for _, tc := range []struct {
		name, client, task string
		args               []string
		open               bool
	}{
		{"default", "claude", "inspect \ufffd", []string{"run", dir, "inspect", "\ufffd"}, false},
		{"client", "client-\ufffd", "task-\ufffd", []string{"run", "--client", "client-\ufffd", dir, "task-\ufffd"}, false},
		{"open before client", "client-\ufffd", "task-\ufffd", []string{"run", "--open", "--client", "client-\ufffd", dir, "task-\ufffd"}, true},
		{"open after client", "client-\ufffd", "task-\ufffd", []string{"run", "--client", "client-\ufffd", "--open", dir, "task-\ufffd"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call, err := command.call(tc.args)
			want := map[string]string{"project": filepath.Base(dir), "path": dir, "task": tc.task, "client": tc.client}
			if err != nil || call.method != http.MethodPost || call.path != "/v1/runs" || !reflect.DeepEqual(call.input, want) || (call.open != nil) != tc.open {
				t.Fatalf("valid U+FFFD command did not preserve its input: %v", err)
			}
		})
	}
}
