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
func TestProjectOpenRejectsInvalidUTF8WorkingDirectory(t *testing.T) {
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
	command, ok := findCommand("project")
	if !ok || command.call == nil {
		t.Fatal("registered project command is unavailable")
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"omitted directory", []string{"project", "open"}},
		{"relative dot", []string{"project", "open", "."}},
		{"cockpit omitted directory", []string{"project", "open", "--open"}},
		{"cockpit relative dot", []string{"project", "open", "--open", "."}},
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
