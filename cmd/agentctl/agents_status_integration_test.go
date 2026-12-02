package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestStatusSubprocess(t *testing.T) {
	if os.Getenv("AC_TEST_STATUS_CHILD") != "1" {
		t.Skip("status subprocess")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AC_TEST_STATUS_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestStatusCLIAndMCP(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires Unix socket and stdio integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "ac-status-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	launches := make(captureLaunch, 4)
	handler, err := service.New(dir, launches)
	if err != nil {
		t.Fatal(err)
	}
	var observedPath atomic.Value
	observedPath.Store("")
	reads := make(chan struct{}, 20)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
		if r.Method == "GET" && r.URL.Path == observedPath.Load().(string) {
			select {
			case reads <- struct{}{}:
			default:
			}
		}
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
	call(owner, "POST", "/v1/runs", map[string]string{"path": dir, "task": "status test", "client": "claude"}, &runInfo)
	runPath := "/v1/runs/" + runInfo.ID
	observedPath.Store(runPath)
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
	coord := next()
	coordAPI := localapi.New(socket, coord.Token)
	call(coordAPI, "POST", runPath+"/workers", map[string]string{"name": "child", "task": "review"}, nil)
	child := next()
	childAPI := localapi.New(socket, child.Token)
	call(childAPI, "POST", "/v1/workers/"+child.ID+"/state", map[string]string{"state": "working"}, nil)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(runID, token string, args ...string) *exec.Cmd {
		t.Helper()
		encoded, _ := json.Marshal(args)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestStatusSubprocess$")
		cmd.Env = append(os.Environ(), "AC_TEST_STATUS_CHILD=1", "AC_TEST_STATUS_ARGS="+string(encoded), "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+coord.ID, "AGENT_COMMANDER_RUN_ID="+runID, "AGENT_COMMANDER_TOKEN="+token)
		return cmd
	}
	mcpCmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	mcpCmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_WORKER_ID="+coord.ID, "AGENT_COMMANDER_RUN_ID="+runInfo.ID, "AGENT_COMMANDER_TOKEN="+coord.Token, "AGENT_COMMANDER_ROLE=coordinator")
	client := mcp.NewClient(&mcp.Implementation{Name: "status-integration", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: mcpCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	cli, err := command(runInfo.ID, coord.Token, "status").CombinedOutput()
	if err != nil {
		t.Fatalf("CLI status: %s (%v)", cli, err)
	}
	mcpResult, err := callMCP(ctx, session, "commander_status", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var cliValue, mcpValue any
	if json.Unmarshal(cli, &cliValue) != nil || json.Unmarshal(mcpResult, &mcpValue) != nil || !reflect.DeepEqual(cliValue, mcpValue) {
		t.Fatalf("immediate statuses differ: CLI %s MCP %s", cli, mcpResult)
	}
	if bytes.Contains(cli, []byte(`"output"`)) {
		t.Fatalf("CLI returned console output: %s", cli)
	}
	// The legacy wait observes only changes in the shared projection.
	for len(reads) > 0 {
		<-reads
	}
	cmd := command(runInfo.ID, coord.Token, "status", "--wait-seconds", "10", "--wait-for-workers")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reads:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	call(childAPI, "POST", "/v1/workers/"+child.ID+"/output", map[string]any{"text": "console-only"}, nil)
	// State is a projected change and wakes the wait on the next poll.
	call(childAPI, "POST", "/v1/workers/"+child.ID+"/state", map[string]string{"state": "idle"}, nil)
	if err := cmd.Wait(); err != nil || !bytes.Contains(stdout.Bytes(), []byte(`"idle"`)) || bytes.Contains(stdout.Bytes(), []byte("console-only")) {
		t.Fatalf("CLI wait: %s %s (%v)", stdout.String(), stderr.String(), err)
	}
	// Both surfaces must skip waiting once the direct child's turn is idle.
	cli, err = command(runInfo.ID, coord.Token, "status", "--wait-seconds", "10", "--wait-for-workers").CombinedOutput()
	if err != nil {
		t.Fatalf("settled CLI: %s (%v)", cli, err)
	}
	mcpResult, err = callMCP(ctx, session, "commander_status", map[string]any{"wait_seconds": 10, "wait_for_workers": true})
	if err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(cli, &cliValue) != nil || json.Unmarshal(mcpResult, &mcpValue) != nil || !reflect.DeepEqual(cliValue, mcpValue) {
		t.Fatalf("settled statuses differ: %s / %s", cli, mcpResult)
	}
	call(childAPI, "POST", "/v1/workers/"+child.ID+"/state", map[string]string{"state": "working"}, nil)
	for len(reads) > 0 {
		<-reads
	}
	type mcpAnswer struct {
		data json.RawMessage
		err  error
	}
	mcpAnswers := make(chan mcpAnswer, 1)
	go func() {
		data, err := callMCP(ctx, session, "commander_status", map[string]any{"wait_seconds": 10, "wait_for_workers": true})
		mcpAnswers <- mcpAnswer{data, err}
	}()
	select {
	case <-reads:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	call(childAPI, "POST", "/v1/workers/"+child.ID+"/state", map[string]string{"state": "waiting"}, nil)
	select {
	case answer := <-mcpAnswers:
		if answer.err != nil || !bytes.Contains(answer.data, []byte(`"waiting"`)) {
			t.Fatalf("MCP change wait: %s (%v)", answer.data, answer.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for len(reads) > 0 {
		<-reads
	}
	mcpCtx, cancelMCP := context.WithCancel(ctx)
	go func() {
		data, err := callMCP(mcpCtx, session, "commander_status", map[string]any{"wait_seconds": 30})
		mcpAnswers <- mcpAnswer{data, err}
	}()
	select {
	case <-reads:
		cancelMCP()
	case <-ctx.Done():
		cancelMCP()
		t.Fatal(ctx.Err())
	}
	select {
	case answer := <-mcpAnswers:
		if answer.err == nil || len(answer.data) != 0 {
			t.Fatalf("MCP cancellation returned snapshot: %s (%v)", answer.data, answer.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Cancellation propagates out of the CLI instead of printing a snapshot.
	for len(reads) > 0 {
		<-reads
	}
	cmd = command(runInfo.ID, coord.Token, "status", "--wait-seconds", "30")
	stdout.Reset()
	stderr.Reset()
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reads:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil || stdout.Len() != 0 || (!strings.Contains(stderr.String(), "context canceled") && !strings.Contains(stderr.String(), "interrupt signal received")) {
		t.Fatalf("cancel status stdout=%s stderr=%s (%v)", stdout.String(), stderr.String(), err)
	}
	for _, tc := range []struct{ runID, token, want string }{{runInfo.ID, "", "scoped credential"}, {runInfo.ID, "invalid-token", "(401)"}, {"../escape", coord.Token, "run identity"}} {
		out, err := command(tc.runID, tc.token, "status").CombinedOutput()
		if err == nil || !strings.Contains(string(out), tc.want) {
			t.Fatalf("expected denial %q: %s (%v)", tc.want, out, err)
		}
	}
	otherDir := filepath.Join(dir, "other")
	if err := os.Mkdir(otherDir, 0700); err != nil {
		t.Fatal(err)
	}
	var otherRun service.Run
	call(owner, "POST", "/v1/runs", map[string]string{"path": otherDir, "task": "other", "client": "claude"}, &otherRun)
	next()
	out, err := command(otherRun.ID, coord.Token, "status").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "(403)") {
		t.Fatalf("cross-project read: %s (%v)", out, err)
	}
}
