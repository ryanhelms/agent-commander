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
	"agentcommander/internal/service"
	"agentcommander/internal/worktrees"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestResultSubprocess(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_RESULT_CHILD") != "1" {
		t.Skip("result subprocess")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AGENT_COMMANDER_TEST_RESULT_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestResultCLIAndMCP(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1 for Unix socket and stdio integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-result-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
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
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(repo, "add", "base.txt")
	git(repo, "commit", "--no-gpg-sign", "-m", "base")
	socket := filepath.Join(dir, "s.sock")
	launches := make(captureLaunch, 4)
	handler, err := service.New(dir, launches)
	if err != nil {
		t.Fatal(err)
	}
	resultBodies := make(chan []byte, 10)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/result") {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "read error", 500)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			resultBodies <- body
		}
		handler.ServeHTTP(w, r)
	})}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	owner := localapi.New(socket, "")
	call := func(client *localapi.Client, method, path string, input, out any) {
		t.Helper()
		raw, err := client.Do(ctx, method, path, input)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var runInfo service.Run
	call(owner, "POST", "/v1/runs", map[string]string{"path": repo, "task": "review", "client": "claude"}, &runInfo)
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
		t.Fatal("coding worker has no source")
	}
	worktree, err := worktrees.New()
	if err != nil {
		t.Fatal(err)
	}
	created, err := worktree.Create(ctx, *worker.CodingSource, worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if created.Path != worker.Worktree {
		t.Fatal("coding worktree differs from assignment")
	}
	if err := os.WriteFile(filepath.Join(created.Path, "change.txt"), []byte("change\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(created.Path, "add", "change.txt")
	git(created.Path, "commit", "--no-gpg-sign", "-m", "worker change")
	revision := git(created.Path, "rev-parse", "HEAD")
	call(coordAPI, "POST", "/v1/runs/"+runInfo.ID+"/workers", map[string]string{"name": "sibling", "task": "review"}, nil)
	sibling := next()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(workerID, token string, args ...string) ([]byte, error) {
		t.Helper()
		encoded, _ := json.Marshal(args)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestResultSubprocess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_RESULT_CHILD=1", "AGENT_COMMANDER_TEST_RESULT_ARGS="+string(encoded), "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+workerID, "AGENT_COMMANDER_TOKEN="+token)
		return cmd.CombinedOutput()
	}
	findings := "--literal $HOME and `quotes` $(not-run)"
	tests := []resultTest{{"go test ./...", "passed"}, {"literal $(not-run)", "not run"}}
	args := []string{"result", "--revision", revision, "--test", tests[0].Command, tests[0].Outcome, "--test", tests[1].Command, tests[1].Outcome, "--", findings}
	output, err := command(worker.ID, worker.Token, args...)
	if err != nil {
		t.Fatalf("CLI result: %s (%v)", output, err)
	}
	var response map[string]string
	if err := json.Unmarshal(output, &response); err != nil || response["id"] != worker.ID || response["result"] != findings {
		t.Fatalf("CLI response %s (%v)", output, err)
	}
	var cliBody resultInput
	if err := json.Unmarshal(<-resultBodies, &cliBody); err != nil {
		t.Fatal(err)
	}
	want := resultInput{Result: findings, Revision: revision, Tests: tests}
	if !reflect.DeepEqual(cliBody, want) {
		t.Fatalf("CLI sent %#v, want %#v", cliBody, want)
	}
	mcpCmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	mcpCmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+worker.ID, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+worker.Token, "AGENT_COMMANDER_ROLE=worker")
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "result-integration", Version: "1"}, nil)
	session, err := mcpClient.Connect(ctx, &mcp.CommandTransport{Command: mcpCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	mcpResult, err := callMCP(ctx, session, "commander_result", want)
	if err != nil {
		t.Fatal(err)
	}
	var mcpResponse map[string]string
	if err := json.Unmarshal(mcpResult, &mcpResponse); err != nil || !reflect.DeepEqual(mcpResponse, response) {
		t.Fatalf("MCP result differs: %s (%v)", mcpResult, err)
	}
	var mcpBody resultInput
	if err := json.Unmarshal(<-resultBodies, &mcpBody); err != nil || !reflect.DeepEqual(mcpBody, want) {
		t.Fatalf("MCP body differs: %#v (%v)", mcpBody, err)
	}
	findWorker := func(id string) service.Worker {
		t.Helper()
		var run service.Run
		call(owner, "GET", "/v1/runs/"+runInfo.ID, nil, &run)
		for _, w := range run.Workers {
			if w.ID == id {
				return *w
			}
		}
		t.Fatal("worker missing")
		return service.Worker{}
	}
	got := findWorker(worker.ID)
	if got.Handoff == nil || got.Handoff.Revision != revision || got.Handoff.Findings != findings || !reflect.DeepEqual(got.Handoff.Tests, []service.CodingTest{{Command: tests[0].Command, Outcome: tests[0].Outcome}, {Command: tests[1].Command, Outcome: tests[1].Outcome}}) {
		t.Fatalf("coding handoff does not retain evidence: %+v", got.Handoff)
	}
	output, err = command(sibling.ID, sibling.Token, "result", "--test", "ignored", "pass", "ordinary findings")
	if err != nil {
		t.Fatalf("ordinary result: %s (%v)", output, err)
	}
	<-resultBodies
	if got := findWorker(sibling.ID); got.Result != "ordinary findings" || got.Handoff != nil {
		t.Fatalf("unexpected ordinary handoff: %+v", got)
	}
	output, err = command(sibling.ID, sibling.Token, "result", "plain result")
	if err != nil {
		t.Fatalf("plain CLI result: %s (%v)", output, err)
	}
	var plainBody map[string]any
	if err := json.Unmarshal(<-resultBodies, &plainBody); err != nil {
		t.Fatal(err)
	}
	if _, ok := plainBody["tests"]; ok {
		t.Fatalf("CLI included omitted tests: %#v", plainBody)
	}
	siblingCmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	siblingCmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+sibling.ID, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+sibling.Token, "AGENT_COMMANDER_ROLE=worker")
	siblingSession, err := mcpClient.Connect(ctx, &mcp.CommandTransport{Command: siblingCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer siblingSession.Close()
	for _, value := range []any{nil, []any{}} {
		if _, err := callMCP(ctx, siblingSession, "commander_result", map[string]any{"result": "plain result", "tests": value}); err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		if err := json.Unmarshal(<-resultBodies, &body); err != nil || !reflect.DeepEqual(body, plainBody) {
			t.Fatalf("MCP tests=%#v sent %#v, CLI sent %#v (%v)", value, body, plainBody, err)
		}
	}
	for _, tc := range []struct{ token, want string }{{"", "(403)"}, {sibling.Token, "(403)"}, {"bad-token", "(401)"}} {
		out, err := command(worker.ID, tc.token, "result", "forged")
		if err == nil || !strings.Contains(string(out), tc.want) {
			t.Fatalf("unauthorized result: %s (%v)", out, err)
		}
		<-resultBodies
	}
	out, err := command(worker.ID, worker.Token, "result", "--revision", strings.Repeat("0", 40), "invalid revision")
	if err == nil || !strings.Contains(string(out), "(409)") {
		t.Fatalf("invalid revision accepted: %s (%v)", out, err)
	}
	<-resultBodies
	if got := findWorker(worker.ID); got.Result != findings || got.Handoff == nil || got.Handoff.Revision != revision {
		t.Fatal("failed result changed existing handoff")
	}
	call(owner, "POST", "/v1/workers/"+worker.ID+"/stop", struct{}{}, nil)
	out, err = command(worker.ID, worker.Token, "result", "after stop")
	if err == nil || !strings.Contains(string(out), "(409)") {
		t.Fatalf("stopped worker result accepted: %s (%v)", out, err)
	}
	<-resultBodies
}
