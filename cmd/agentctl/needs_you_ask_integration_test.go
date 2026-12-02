package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAskSubprocess(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_ASK_CHILD") != "1" {
		t.Skip("ask subprocess")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AGENT_COMMANDER_TEST_ASK_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestAskCLIAndMCP(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1 for Unix socket and stdio integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-ask-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	launches := make(captureLaunch, 3)
	startService := func() *http.Server {
		t.Helper()
		handler, err := service.New(dir, launches)
		if err != nil {
			t.Fatal(err)
		}
		listener, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: handler}
		go server.Serve(listener)
		t.Cleanup(func() { server.Close() })
		return server
	}
	server := startService()
	owner := localapi.New(socket, "")
	call := func(client *localapi.Client, method, path string, in, out any) {
		t.Helper()
		raw, err := client.Do(ctx, method, path, in)
		if err != nil {
			t.Fatal(err)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var runInfo service.Run
	call(owner, "POST", "/v1/runs", map[string]string{"path": dir, "task": "review", "client": "claude"}, &runInfo)
	nextLaunch := func() service.LaunchSpec {
		t.Helper()
		select {
		case spec := <-launches:
			return spec
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return service.LaunchSpec{}
		}
	}
	coordinator := nextLaunch()
	coordAPI := localapi.New(socket, coordinator.Token)
	delegate := func(name string) service.LaunchSpec {
		t.Helper()
		call(coordAPI, "POST", "/v1/runs/"+runInfo.ID+"/workers", map[string]string{"name": name, "task": "review " + name}, nil)
		return nextLaunch()
	}
	worker, other := delegate("requester"), delegate("other")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(workerID, token string, args ...string) ([]byte, error) {
		t.Helper()
		encoded, _ := json.Marshal(args)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestAskSubprocess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_ASK_CHILD=1", "AGENT_COMMANDER_TEST_ASK_ARGS="+string(encoded),
			"AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+workerID, "AGENT_COMMANDER_TOKEN="+token)
		return cmd.CombinedOutput()
	}
	const questionText = "Which $HOME?\nKeep `literal` and quotes."
	args := []string{"ask", "--idempotency-key", "retry-key", questionText}
	output, err := command(worker.ID, worker.Token, args...)
	var first service.Question
	if err != nil || json.Unmarshal(output, &first) != nil || first.ID == "" || first.WorkerID != worker.ID || first.Question != questionText || first.Status != "pending" {
		t.Fatalf("ask: %s (%v)", output, err)
	}
	for _, token := range []string{"", other.Token} {
		if output, err := command(worker.ID, token, "ask", "forged"); err == nil || !strings.Contains(string(output), "(403)") {
			t.Fatalf("unauthorized caller asked as worker: %s (%v)", output, err)
		}
	}
	output, err = command(other.ID, other.Token, args...)
	var second service.Question
	if err != nil || json.Unmarshal(output, &second) != nil || second.ID == first.ID || second.WorkerID != other.ID || second.Question != questionText {
		t.Fatalf("same key crossed worker scope: %s (%v)", output, err)
	}
	if output, err := command(worker.ID, worker.Token, "ask", "--idempotency-key", "retry-key", "changed question"); err == nil || !strings.Contains(string(output), "(409)") {
		t.Fatalf("changed retry was not rejected: %s (%v)", output, err)
	}
	output, err = command(worker.ID, worker.Token, "ask", "--", "--literal")
	var literal service.Question
	if err != nil || json.Unmarshal(output, &literal) != nil || literal.Question != "--literal" {
		t.Fatalf("unkeyed literal question: %s (%v)", output, err)
	}

	mcpCmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	mcpCmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket,
		"AGENT_COMMANDER_WORKER_ID="+worker.ID, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+worker.Token, "AGENT_COMMANDER_ROLE=worker")
	client := mcp.NewClient(&mcp.Implementation{Name: "ask-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: mcpCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	raw, err := callMCP(ctx, session, "commander_ask", map[string]string{"question": questionText, "idempotency_key": "retry-key"})
	var replay service.Question
	if err != nil || json.Unmarshal(raw, &replay) != nil || replay.ID != first.ID || replay.Status != "pending" {
		t.Fatalf("MCP did not recover CLI question: %s (%v)", raw, err)
	}
	for _, key := range []string{"", "  "} {
		prompt := "question for key " + fmt.Sprintf("%q", key)
		output, err := command(worker.ID, worker.Token, "ask", "--idempotency-key", key, prompt)
		var cliQuestion service.Question
		if err != nil || json.Unmarshal(output, &cliQuestion) != nil || cliQuestion.ID == "" {
			t.Fatalf("CLI ask with key %q: %s (%v)", key, output, err)
		}
		raw, err := callMCP(ctx, session, "commander_ask", map[string]string{"question": prompt, "idempotency_key": key})
		var mcpQuestion service.Question
		if err != nil || json.Unmarshal(raw, &mcpQuestion) != nil || mcpQuestion.ID == "" {
			t.Fatalf("MCP ask with key %q: %s (%v)", key, raw, err)
		}
		if (cliQuestion.ID == mcpQuestion.ID) != (key != "") {
			t.Fatalf("key %q returned CLI %s and MCP %s", key, cliQuestion.ID, mcpQuestion.ID)
		}
	}
	if raw, err := callMCP(ctx, session, "commander_ask", map[string]string{"question": "different question", "idempotency_key": "  "}); err == nil || !strings.Contains(err.Error(), "(409)") {
		t.Fatalf("whitespace key accepted a different question: %s (%v)", raw, err)
	}
	call(owner, "POST", "/v1/requests/"+first.ID+"/reply", map[string]string{"answer": "Use the first option"}, nil)
	raw, err = callMCP(ctx, session, "commander_ask", map[string]string{"question": questionText, "idempotency_key": "retry-key"})
	if err != nil || json.Unmarshal(raw, &replay) != nil || replay.ID != first.ID || replay.Status != "answered" || replay.Answer != "Use the first option" {
		t.Fatalf("settled replay lost original question: %s (%v)", raw, err)
	}

	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	startService()
	output, err = command(worker.ID, worker.Token, args...)
	if err != nil || json.Unmarshal(output, &replay) != nil || replay.ID != first.ID || replay.Status != "answered" || replay.Answer != "Use the first option" {
		t.Fatalf("restart lost the original receipt: %s (%v)", output, err)
	}
}
