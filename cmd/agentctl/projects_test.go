package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"agentcommander/internal/service"
)

func TestProjectCLI(t *testing.T) {
	t.Chdir(t.TempDir())
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	checkout := filepath.Join(cwd, "nested checkout")
	if err := os.Mkdir(checkout, 0700); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, method, path, open string
		args                     []string
		want                     map[string]string
	}{
		{"list", "GET", "/v1/projects", "", []string{"project", "list"}, nil},
		{"list workspace", "GET", "/v1/projects?workspace_id=w%2B1%26two", "", []string{"project", "list", "--workspace", "w+1&two"}, nil},
		{"open working directory", "POST", "/v1/projects", "project", []string{"project", "open", "--open"}, map[string]string{"path": cwd}},
		{"open explicit directory", "POST", "/v1/projects", "", []string{"project", "open", "nested checkout"}, map[string]string{"path": checkout}},
		{"run working directory", "POST", "/v1/runs", "run", []string{"run", "--open", "--cwd", "Inspect the folder"}, map[string]string{
			"path": cwd, "project": filepath.Base(cwd), "task": "Inspect the folder", "client": "claude",
		}},
		{"explicit directory and literal task option", "POST", "/v1/runs", "", []string{"run", "--client", "codex", checkout, "Explain", "--open"}, map[string]string{
			"path": checkout, "project": "nested checkout", "task": "Explain --open", "client": "codex",
		}},
		{"registered project", "POST", "/v1/runs", "", []string{"run", "--project", "p-123", "Inspect", "--open"}, map[string]string{
			"project_id": "p-123", "task": "Inspect --open", "client": "claude",
		}},
		{"registered project with client and open", "POST", "/v1/runs", "run", []string{"run", "--client", "codex", "--open", "--project", "p-123", "Inspect"}, map[string]string{
			"project_id": "p-123", "task": "Inspect", "client": "codex",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, open := cockpitLaunchArgs(tc.args)
			cmd, _ := findCommand(tc.args[0])
			call, err := cmd.call(tc.args)
			method, path, input := call.method, call.path, call.input
			if err != nil || method != tc.method || path != tc.path || open != tc.open || (call.open != nil) != (tc.open != "") {
				t.Fatalf("got %q %q open=%q err=%v", method, path, open, err)
			}
			if input == nil && tc.want == nil {
				return
			}
			if !reflect.DeepEqual(input, tc.want) {
				t.Fatalf("got %#v, want %#v", input, tc.want)
			}
		})
	}
}

func TestProjectListRejectsInvalidWorkspaceArguments(t *testing.T) {
	for _, args := range [][]string{
		{"project", "list", "--workspace"},
		{"project", "list", "--workspace", ""},
		{"project", "list", "--workspace", "w-1", "extra"},
		{"project", "list", "--other", "w-1"},
	} {
		if _, err := projectCommand.call(args); err == nil {
			t.Errorf("accepted invalid project listing arguments %q", args)
		}
	}
}

func TestProjectListWorkspaceRealService(t *testing.T) {
	dir, err := os.MkdirTemp("", "ac-project-cli-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	handler, err := service.New(filepath.Join(dir, "state"), nil)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/v1/workspaces", nil))
	var workspaces struct {
		Workspaces []struct {
			ID string `json:"id"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &workspaces); w.Code != http.StatusOK || err != nil || len(workspaces.Workspaces) != 1 {
		t.Fatalf("workspace response %d %s: %v", w.Code, w.Body.String(), err)
	}
	socket := filepath.Join(dir, "service.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	t.Setenv("AGENT_COMMANDER_SOCKET", socket)
	t.Setenv("AGENT_COMMANDER_HOME", dir)
	t.Setenv("AGENT_COMMANDER_TOKEN", "")
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStdout := os.Stdout
	os.Stdout = writer
	t.Cleanup(func() { os.Stdout = oldStdout })
	runErr := run([]string{"project", "list", "--workspace", workspaces.Workspaces[0].ID})
	_ = writer.Close()
	os.Stdout = oldStdout
	output, readErr := io.ReadAll(reader)
	_ = reader.Close()
	var result struct {
		Projects []json.RawMessage `json:"projects"`
	}
	decodeErr := json.Unmarshal(output, &result)
	if runErr != nil || readErr != nil || decodeErr != nil || result.Projects == nil || len(result.Projects) != 0 {
		t.Fatalf("project list output %q, run %v, read %v", output, runErr, readErr)
	}
}

func TestRunProjectRejectsInvalidIdentifiersAndMissingTask(t *testing.T) {
	for _, args := range [][]string{
		{"run", "--project"}, {"run", "--project", "p-123"},
		{"run", "--project", "", "task"}, {"run", "--project", "../other", "task"},
		{"run", "--project", "p-123\n", "task"}, {"run", "--project", " p-123", "task"},
	} {
		if _, err := runCommand.call(args); err == nil {
			t.Errorf("accepted invalid project launch arguments %q", args)
		}
	}
}

func TestRunListProjectArguments(t *testing.T) {
	for _, tc := range []struct {
		args []string
		path string
	}{
		{[]string{"list"}, "/v1/runs"},
		{[]string{"list", "--project", "p+one"}, "/v1/runs?project_id=p%2Bone"},
	} {
		call, err := listCommand.call(tc.args)
		if err != nil || call.method != "GET" || call.path != tc.path {
			t.Errorf("%q returned %+v, %v", tc.args, call, err)
		}
	}
	for _, args := range [][]string{
		{"list", "--project"}, {"list", "--project", ""},
		{"list", "--project", "../other"}, {"list", "--project", " p-one"},
		{"list", "--project", "p-one\n"}, {"list", "--project", "p-one", "extra"},
	} {
		if _, err := listCommand.call(args); err == nil {
			t.Errorf("accepted invalid run listing arguments %q", args)
		}
	}
}

func TestProjectCockpitResultURL(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	for kind, prefix := range map[string]string{"run": "r-", "project": "p-"} {
		got, err := cockpitResultURL(kind, []byte(`{"id":"`+prefix+id+`"}`))
		if want := "agentcommander://" + kind + "/" + prefix + id; err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	}
	if _, err := cockpitResultURL("run", []byte(`{"id":"p-`+id+`"}`)); err == nil {
		t.Fatal("run opening accepted a project ID")
	}
	if _, err := cockpitResultURL("run", []byte(`{"id":"r-value?path=/other"}`)); err == nil {
		t.Fatal("run opening accepted a URL fragment as an ID")
	}
}
