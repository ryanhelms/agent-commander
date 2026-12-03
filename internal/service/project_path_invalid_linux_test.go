//go:build linux

package service

import (
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"
)

// This fixture creates a synthetic directory and symlink in a test-owned
// temporary directory. It does not open a service, credential store, or socket.
func TestProjectPathRejectsInvalidUTF8AfterSymlinkResolution(t *testing.T) {
	root := t.TempDir()
	invalid := filepath.Join(root, "project-"+string([]byte{0xff}))
	if err := os.Mkdir(invalid, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "project-link")
	if err := os.Symlink(invalid, link); err != nil {
		t.Fatal(err)
	}
	// The input is a valid UTF-8 path whose cleaned spelling resolves to an
	// existing directory with an invalid UTF-8 component.
	input := root + string(os.PathSeparator) + "." + string(os.PathSeparator) + "project-link"
	resolved, err := filepath.EvalSymlinks(filepath.Clean(input))
	if err != nil || !utf8.ValidString(input) || utf8.ValidString(resolved) {
		t.Fatalf("invalid UTF-8 symlink fixture was not established: %v", err)
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		t.Fatalf("resolved fixture is not a directory: %v", err)
	}
	if got, err := existingProjectDirectory(input); err == nil || got != "" {
		t.Fatal("project lookup accepted a resolved invalid UTF-8 path")
	}

	s := &service{}
	s.registerAgentsState(nil)
	s.registerWorkspacesState()
	stateOwner[workspacesState](&s.state).Personal = &LocalWorkspace{ID: "ws-fixture", Name: "Personal"}
	run := &Run{Path: input, Project: "fixture"}
	s.agentsState().Runs = []*Run{run}
	if !s.recoverProjects() {
		t.Fatal("legacy run did not acquire a project")
	}
	projects := s.agentsState().Projects
	if len(projects) != 1 || projects[0] == nil || projects[0].Path != filepath.Clean(input) || !utf8.ValidString(projects[0].Path) {
		t.Fatal("recovery did not preserve the clean valid input path")
	}
	if run.ProjectID == "" || run.ProjectID != projects[0].ID || run.Path != input {
		t.Fatal("recovery did not retain the run path and bind its project")
	}
	if s.recoverProjects() || len(s.agentsState().Projects) != 1 {
		t.Fatal("recovery was not idempotent")
	}
}
