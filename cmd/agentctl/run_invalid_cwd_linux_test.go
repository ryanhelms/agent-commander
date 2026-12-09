//go:build linux

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"unicode/utf8"
)

// This test creates a synthetic invalid-byte directory under t.TempDir and
// temporarily changes only the test process's working directory. t.Chdir
// restores the directory before the test-owned fixture is removed.
func TestRunRejectsInvalidUTF8WorkingDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "project-"+string([]byte{0xff}))
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	cwd, err := os.Getwd()
	if err != nil || utf8.ValidString(cwd) {
		t.Fatalf("invalid UTF-8 working directory fixture was not established: %v", err)
	}
	command, ok := findCommand("run")
	if !ok || command.call == nil {
		t.Fatal("registered run command is unavailable")
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"cwd", []string{"run", "--cwd", "task"}},
		{"open cwd", []string{"run", "--open", "--cwd", "task"}},
		{"client cwd", []string{"run", "--client", "claude", "--cwd", "task"}},
		{"open client cwd", []string{"run", "--open", "--client", "claude", "--cwd", "task"}},
		{"client open cwd", []string{"run", "--client", "claude", "--open", "--cwd", "task"}},
		{"relative dot", []string{"run", ".", "task"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call, err := command.call(tc.args)
			if err == nil || err.Error() != "project path is not valid UTF-8" {
				t.Fatalf("invalid working directory did not receive the fixed refusal: %v", err)
			}
			if !reflect.DeepEqual(call, apiCall{}) {
				t.Fatal("invalid working directory produced an API call")
			}
		})
	}
}
