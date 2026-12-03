package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"agentcommander/internal/service"
)

func TestWorkspaceListWithLocalService(t *testing.T) {
	state, err := os.MkdirTemp("/tmp", "ac-workspace-service-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(state) })
	handler, err := service.New(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(state, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	t.Setenv("AGENT_COMMANDER_HOME", state)
	t.Setenv("AGENT_COMMANDER_SOCKET", socket)
	t.Setenv("AGENT_COMMANDER_TOKEN", "")

	invoke := func(args ...string) ([]byte, error) {
		t.Helper()
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		original := os.Stdout
		os.Stdout = writer
		runErr := run(args)
		os.Stdout = original
		_ = writer.Close()
		output, readErr := io.ReadAll(reader)
		_ = reader.Close()
		if readErr != nil {
			t.Fatalf("reading agentctl %v output: %v", args, readErr)
		}
		return output, runErr
	}
	call := func(args ...string) []byte {
		t.Helper()
		output, err := invoke(args...)
		if err != nil {
			t.Fatalf("agentctl %v returned %v", args, err)
		}
		return output
	}

	projectDir := t.TempDir()
	var project struct {
		ID          string `json:"id"`
		WorkspaceID string `json:"workspace_id"`
	}
	if err := json.Unmarshal(call("project", "open", projectDir), &project); err != nil {
		t.Fatal(err)
	}
	var workspaces struct {
		Workspaces []service.LocalWorkspace `json:"workspaces"`
	}
	if err := json.Unmarshal(call("workspace", "list"), &workspaces); err != nil {
		t.Fatal(err)
	}
	if project.ID == "" || project.WorkspaceID == "" || len(workspaces.Workspaces) != 1 ||
		workspaces.Workspaces[0].ID != project.WorkspaceID || workspaces.Workspaces[0].Name != "Personal" {
		t.Fatalf("project %+v and workspaces %+v do not match", project, workspaces.Workspaces)
	}
	var started service.Run
	if err := json.Unmarshal(call("run", "--project", project.ID, "Inspect registered project"), &started); err != nil {
		t.Fatal(err)
	}
	canonicalProjectDir, err := filepath.EvalSymlinks(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	if started.ID == "" || started.ProjectID != project.ID || started.Path != canonicalProjectDir || started.Task != "Inspect registered project" {
		t.Fatalf("run did not resolve the registered project: %+v", started)
	}
	var loaded service.Run
	if err := json.Unmarshal(call("show", started.ID), &loaded); err != nil || loaded.ID != started.ID || loaded.ProjectID != project.ID {
		t.Fatalf("saved run: %+v, %v", loaded, err)
	}
	var otherProject struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(call("project", "open", t.TempDir()), &otherProject); err != nil || otherProject.ID == "" || otherProject.ID == project.ID {
		t.Fatalf("other project: %+v, %v", otherProject, err)
	}
	var otherRun service.Run
	if err := json.Unmarshal(call("run", "--project", otherProject.ID, "Inspect another project"), &otherRun); err != nil || otherRun.ID == "" {
		t.Fatalf("other project run: %+v, %v", otherRun, err)
	}
	var filtered struct {
		Runs []service.Run `json:"runs"`
	}
	if err := json.Unmarshal(call("list", "--project", project.ID), &filtered); err != nil || len(filtered.Runs) != 1 || filtered.Runs[0].ID != started.ID {
		t.Fatalf("project runs: %+v, %v", filtered.Runs, err)
	}
	if err := json.Unmarshal(call("list", "--project", "p-unknown"), &filtered); err != nil || len(filtered.Runs) != 0 {
		t.Fatalf("unknown project runs: %+v, %v", filtered.Runs, err)
	}
	if err := json.Unmarshal(call("list", "--project", otherProject.ID), &filtered); err != nil || len(filtered.Runs) != 1 || filtered.Runs[0].ID != otherRun.ID {
		t.Fatalf("other project runs: %+v, %v", filtered.Runs, err)
	}
	if _, err := invoke("run", "--project", "p-unknown", "task"); err == nil {
		t.Fatal("run accepted an unknown project")
	}
	var root struct {
		ResolvedRoot string `json:"resolved_root"`
		Source       string `json:"source"`
		Resolved     bool   `json:"resolved"`
	}
	readRoot := func(args ...string) {
		t.Helper()
		if err := json.Unmarshal(call(args...), &root); err != nil {
			t.Fatal(err)
		}
	}
	call("workspace", "root", "set", project.WorkspaceID, "local", "/srv/work")
	readRoot("workspace", "root", "get", project.WorkspaceID, "local")
	if root.ResolvedRoot != "/srv/work" || !root.Resolved {
		t.Fatalf("workspace root: %+v", root)
	}
	readRoot("project", "root", "get", project.ID, "local")
	if root.Source != "inherited" || root.ResolvedRoot != "/srv/work" {
		t.Fatalf("inherited root: %+v", root)
	}
	call("project", "root", "set", project.ID, "local", "source")
	readRoot("project", "root", "get", project.ID, "local")
	if root.Source != "overridden" || root.ResolvedRoot != "/srv/work/source" {
		t.Fatalf("overridden root: %+v", root)
	}
	if _, err := invoke("project", "root", "set", project.ID, "local", "../outside"); err == nil {
		t.Fatal("project root accepted a path outside its workspace")
	}
	if _, err := invoke("workspace", "root", "get", project.WorkspaceID); err == nil {
		t.Fatal("workspace root accepted a missing host")
	}
	if _, err := invoke("project", "root", "get", "../other", "local"); err == nil {
		t.Fatal("project root accepted an invalid identifier")
	}
	call("project", "root", "set", project.ID, "local", "")
	readRoot("project", "root", "get", project.ID, "local")
	if root.Source != "inherited" || root.ResolvedRoot != "/srv/work" {
		t.Fatalf("cleared override: %+v", root)
	}
}
