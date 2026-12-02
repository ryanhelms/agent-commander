package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/plugins"
	"agentcommander/internal/plugins/pluginfixture"
	"agentcommander/internal/service"
	"agentcommander/internal/worktrees"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCommitSubprocess(t *testing.T) {
	if os.Getenv("AC_TEST_COMMIT_CHILD") != "1" {
		t.Skip("commit subprocess")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AC_TEST_COMMIT_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestCommitPluginSubprocess(t *testing.T) {
	if os.Getenv("AC_TEST_COMMIT_PLUGIN") != "1" {
		t.Skip("plugin subprocess")
	}
	pluginfixture.ServePages()
	os.Exit(0)
}

func TestCommitCLIAndMCP(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires disposable Git worktree, Unix socket and stdio")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-commit-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	t.Setenv("AC_TEST_COMMIT_PLUGIN", "1")
	repo := filepath.Join(dir, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(path string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", path, "-c", "core.hooksPath=/dev/null"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(repo, "init", "-b", "main")
	git(repo, "config", "user.name", "Commander Test")
	git(repo, "config", "user.email", "qa@example.test")
	git(repo, "config", "core.hooksPath", "/dev/null")
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(repo, "base"), "base\n")
	git(repo, "add", "base")
	git(repo, "commit", "--no-gpg-sign", "-m", "base")

	// Install the actual plugin host fixture with a veto on the commit hook.
	pkg := filepath.Join(dir, "plugin")
	if err := os.MkdirAll(filepath.Join(pkg, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "bin", "server"), program, 0755); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"schema": 2, "id": "fixture.guard", "version": "1.0.0", "api": "1", "name": "Guard",
		"runtime":      map[string]any{"command": []string{"bin/server", "-test.run=^TestCommitPluginSubprocess$"}, "env_allow": []string{"AC_TEST_COMMIT_PLUGIN"}},
		"capabilities": map[string]any{"veto": []string{"commit"}},
		"contributes":  map[string]any{"hooks.operations": []any{map[string]any{"id": "fixture.guard.commits.block", "operation": "commit", "mode": "veto"}}},
	}
	raw, _ := json.Marshal(manifest)
	write(filepath.Join(pkg, plugins.ManifestName), string(raw))
	if _, err := plugins.Install(ctx, dir, pkg, plugins.InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	host := plugins.NewHost(dir)
	t.Cleanup(host.Close)
	launches := make(captureLaunch, 4)
	handler, err := service.NewWithTools(dir, launches, service.ToolSource{Plugins: host})
	if err != nil {
		t.Fatal(err)
	}
	bodies := make(chan []byte, 30)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/coding/commit") {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "read error", 500)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			bodies <- body
		}
		handler.ServeHTTP(w, r)
	})}
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	owner := localapi.New(socket, "")
	call := func(client *localapi.Client, method, path string, input, out any) {
		t.Helper()
		data, err := client.Do(ctx, method, path, input)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		if out != nil {
			if err := json.Unmarshal(data, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var runInfo service.Run
	call(owner, "POST", "/v1/runs", map[string]string{"path": repo, "task": "make a change", "client": "claude"}, &runInfo)
	next := func() service.LaunchSpec {
		t.Helper()
		select {
		case spec := <-launches:
			return spec
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return service.LaunchSpec{}
		}
	}
	coordinator := next()
	coordAPI := localapi.New(socket, coordinator.Token)
	call(coordAPI, "POST", "/v1/runs/"+runInfo.ID+"/workers", map[string]string{"name": "coder", "task": "make change", "kind": "coding"}, nil)
	worker := next()
	if worker.CodingSource == nil {
		t.Fatal("missing coding source")
	}
	gitWorktrees, err := worktrees.New()
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := gitWorktrees.Create(ctx, *worker.CodingSource, worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if checkout.Path != worker.Worktree {
		t.Fatal("worktree differs from assignment")
	}
	call(coordAPI, "POST", "/v1/runs/"+runInfo.ID+"/workers", map[string]string{"name": "sibling", "task": "review"}, nil)
	sibling := next()
	command := func(id, token string, args ...string) ([]byte, error) {
		t.Helper()
		encoded, _ := json.Marshal(args)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestCommitSubprocess$")
		cmd.Env = append(os.Environ(), "AC_TEST_COMMIT_CHILD=1", "AC_TEST_COMMIT_ARGS="+string(encoded), "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+id, "AGENT_COMMANDER_TOKEN="+token)
		return cmd.CombinedOutput()
	}
	name := "--literal $(no-execution)*.txt"
	other := "unselected file.txt"
	write(filepath.Join(checkout.Path, name), "first\n")
	write(filepath.Join(checkout.Path, other), "other\n")
	write(filepath.Join(checkout.Path, "--literal $(no-execution)X.txt"), "not selected\n")
	git(checkout.Path, "add", "--", other)
	base := git(checkout.Path, "rev-parse", "HEAD")
	args := []string{"commit", "--message", "literal $HOME `subject`", "--", name}
	out, err := command(worker.ID, worker.Token, args...)
	<-bodies
	if err == nil || !strings.Contains(string(out), "fixture.guard") || !strings.Contains(string(out), "(403)") || git(checkout.Path, "rev-parse", "HEAD") != base {
		t.Fatalf("commit veto failed: %s (%v)", out, err)
	}
	call(owner, "POST", "/v1/hooks/fixture.guard.commits.block/disable", nil, nil)
	out, err = command(worker.ID, worker.Token, args...)
	if err != nil {
		t.Fatalf("CLI commit: %s (%v)", out, err)
	}
	var response map[string]string
	if err := json.Unmarshal(out, &response); err != nil || response["revision"] == "" || response["revision"] != git(checkout.Path, "rev-parse", "HEAD") {
		t.Fatalf("unexpected CLI response: %s (%v)", out, err)
	}
	var cliBody commitInput
	if err := json.Unmarshal(<-bodies, &cliBody); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cliBody, commitInput{Files: []string{name}, Message: args[2]}) {
		t.Fatalf("CLI payload: %#v", cliBody)
	}
	if got := git(checkout.Path, "show", "--pretty=format:", "--name-only", "HEAD"); got != name {
		t.Fatalf("wrong committed paths %q", got)
	}
	if _, err := os.Stat(filepath.Join(checkout.Path, other)); err != nil {
		t.Fatal("unselected path missing")
	}
	if got := git(checkout.Path, "status", "--porcelain", "--", other); !strings.Contains(got, other) {
		t.Fatalf("unselected change not preserved: %q", got)
	}
	if got := git(checkout.Path, "diff", "--cached", "--name-only", "--", other); got != other {
		t.Fatalf("unselected staged change not preserved: %q", got)
	}

	mcpCmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	mcpCmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+worker.ID, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+worker.Token, "AGENT_COMMANDER_ROLE=worker")
	client := mcp.NewClient(&mcp.Implementation{Name: "commit-integration", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: mcpCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	// With no further changes to the selected path, the existing service
	// returns the current revision for the same payload through MCP.
	sameResult, err := callMCP(ctx, session, "commander_commit", cliBody)
	if err != nil {
		t.Fatal(err)
	}
	var sameBody commitInput
	var sameResponse map[string]string
	if err := json.Unmarshal(<-bodies, &sameBody); err != nil || !reflect.DeepEqual(sameBody, cliBody) {
		t.Fatalf("CLI/MCP payload mismatch: %#v (%v)", sameBody, err)
	}
	if err := json.Unmarshal(sameResult, &sameResponse); err != nil || !reflect.DeepEqual(sameResponse, response) {
		t.Fatalf("CLI/MCP no-change response mismatch: %s (%v)", sameResult, err)
	}
	mcpInput := commitInput{Files: []string{other}, Message: "MCP selected"}
	mcpResult, err := callMCP(ctx, session, "commander_commit", mcpInput)
	if err != nil {
		t.Fatal(err)
	}
	var mcpBody commitInput
	if err := json.Unmarshal(<-bodies, &mcpBody); err != nil || !reflect.DeepEqual(mcpBody, mcpInput) {
		t.Fatalf("MCP payload %#v (%v)", mcpBody, err)
	}
	var mcpResponse map[string]string
	if err := json.Unmarshal(mcpResult, &mcpResponse); err != nil || mcpResponse["revision"] != git(checkout.Path, "rev-parse", "HEAD") {
		t.Fatalf("MCP result: %s (%v)", mcpResult, err)
	}
	if got := git(checkout.Path, "show", "--pretty=format:", "--name-only", "HEAD"); got != other {
		t.Fatalf("MCP committed paths %q", got)
	}
	for _, tc := range []struct{ id, token, want string }{{worker.ID, "", "(403)"}, {worker.ID, sibling.Token, "(403)"}, {worker.ID, "bad-token", "(401)"}, {sibling.ID, sibling.Token, "(409)"}} {
		out, err := command(tc.id, tc.token, "commit", "--message", "forbidden", "--", name)
		<-bodies
		if err == nil || !strings.Contains(string(out), tc.want) {
			t.Fatalf("denial (%s): %s (%v)", tc.want, out, err)
		}
	}
	for _, bad := range [][]string{{"commit", "--message", "", "--", name}, {"commit", "--message", "msg"}, {"commit", "--message", "msg", "--", "../outside"}} {
		out, err := command(worker.ID, worker.Token, bad...)
		<-bodies
		if err == nil || !strings.Contains(string(out), "(409)") {
			t.Fatalf("invalid input %q: %s (%v)", bad, out, err)
		}
	}
	git(checkout.Path, "checkout", "-b", "wrong-branch")
	out, err = command(worker.ID, worker.Token, "commit", "--message", "wrong branch", "--", name)
	<-bodies
	if err == nil || !strings.Contains(string(out), "(409)") {
		t.Fatalf("wrong branch accepted: %s (%v)", out, err)
	}
	call(owner, "POST", "/v1/workers/"+worker.ID+"/stop", struct{}{}, nil)
	out, err = command(worker.ID, worker.Token, "commit", "--message", "after stop", "--", name)
	<-bodies
	if err == nil || !strings.Contains(string(out), "(409)") {
		t.Fatalf("stopped worker accepted: %s (%v)", out, err)
	}
}
