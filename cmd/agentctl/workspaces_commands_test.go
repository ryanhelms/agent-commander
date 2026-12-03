package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceCommandArguments(t *testing.T) {
	command, ok := findCommand("workspace")
	if !ok {
		t.Fatal("workspace command is not registered")
	}
	for _, args := range [][]string{
		{"workspace"},
		{"workspace", "unknown"},
		{"workspace", "list", "extra"},
	} {
		if _, err := command.call(args); err != errInvalidArgs {
			t.Errorf("%v returned %v, want invalid arguments", args, err)
		}
	}
}

func TestWorkspaceListCommandOutput(t *testing.T) {
	dir, err := os.MkdirTemp("", "ac-workspace-cli-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "service.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, 1)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"workspaces":[{"id":"ws-example","name":"Personal"}]}`)
	})}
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
	runErr := run([]string{"workspace", "list"})
	_ = writer.Close()
	os.Stdout = oldStdout
	output, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if runErr != nil || readErr != nil {
		t.Fatalf("list returned %v, read returned %v", runErr, readErr)
	}
	if got := <-requests; got != "GET /v1/workspaces" {
		t.Fatalf("request was %q", got)
	}
	var result struct {
		Workspaces []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		t.Fatalf("invalid output %q: %v", output, err)
	}
	if len(result.Workspaces) != 1 || result.Workspaces[0].ID != "ws-example" || result.Workspaces[0].Name != "Personal" {
		t.Fatalf("unexpected output: %s", output)
	}
}
