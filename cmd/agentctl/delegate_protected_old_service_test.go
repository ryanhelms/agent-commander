package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// This snapshot predates the protected route; it is compiled and run rather
// than replaced by a mock 404 handler. The launcher and socket are fixtures.
const oldDelegationService = "b1e40af898e01b29379c4a2fc7eade444182d83c"

const oldServiceFixture = `package main
import ("context";"encoding/json";"fmt";"net";"net/http";"os";"sync/atomic";"agentcommander/internal/service")
type launcher struct{ calls atomic.Int32 }
func (l *launcher) Launch(context.Context,service.LaunchSpec)error{l.calls.Add(1);return nil}
func (l *launcher) Stop(context.Context,string)error{l.calls.Add(1);return nil}
func main(){
 l:=new(launcher); h,e:=service.New(os.Args[2],l);if e!=nil{panic(e)}
 var protected,legacy atomic.Int32
 handler:=http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if r.URL.Path=="/fixture/metrics"{json.NewEncoder(w).Encode(map[string]int32{"protected":protected.Load(),"legacy":legacy.Load(),"launch":l.calls.Load()});return}
  if r.URL.Path=="/v1/runs/run/delegations-v2"{protected.Add(1)}
  if r.URL.Path=="/v1/runs/run/workers"{legacy.Add(1)}
  h.ServeHTTP(w,r)
 })
 listener,e:=net.Listen("unix",os.Args[1]);if e!=nil{panic(e)};fmt.Println("ready");if e=http.Serve(listener,handler);e!=nil{panic(e)}
}`

func TestProtectedDelegateAgainstPinnedOldService(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "dist"), 0700); err != nil {
		t.Fatal(err)
	}
	archive, err := os.MkdirTemp(filepath.Join(root, "dist"), "protected-old-service-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(archive) })
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	git := exec.CommandContext(ctx, "git", "archive", oldDelegationService)
	git.Dir = root
	pipe, err := git.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := git.Start(); err != nil {
		t.Fatal(err)
	}
	tar := exec.CommandContext(ctx, "tar", "-xf", "-", "-C", archive)
	tar.Stdin = pipe
	if output, err := tar.CombinedOutput(); err != nil {
		t.Fatalf("archive extraction: %v %s", err, output)
	}
	if err := git.Wait(); err != nil {
		t.Fatal(err)
	}
	work, err := os.ReadFile(filepath.Join(root, "go.work"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archive, "go.work"), work, 0600); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(archive, "cmd", "protected-old-fixture")
	if err := os.MkdirAll(helper, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(helper, "main.go"), []byte(oldServiceFixture), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(archive, "old-service")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "./cmd/protected-old-fixture")
	build.Dir = archive
	build.Env = append(os.Environ(), "GOWORK="+filepath.Join(archive, "go.work"), "GOPROXY=off", "GOSUMDB=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build pinned service: %v %s", err, output)
	}
	oldCLI := filepath.Join(archive, "old-agentctl")
	buildCLI := exec.CommandContext(ctx, "go", "build", "-o", oldCLI, "./cmd/agentctl")
	buildCLI.Dir = archive
	buildCLI.Env = append(os.Environ(), "GOWORK="+filepath.Join(archive, "go.work"), "GOPROXY=off", "GOSUMDB=off")
	if output, err := buildCLI.CombinedOutput(); err != nil {
		t.Fatalf("build pinned CLI: %v %s", err, output)
	}
	// Keep the Unix socket short on macOS.
	dir, err := os.MkdirTemp("/tmp", "ac-old-protected-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	server := exec.CommandContext(ctx, binary, socket, filepath.Join(dir, "state"))
	out, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	server.Stderr = os.Stderr
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Process.Kill(); _ = server.Wait() }()
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("old service start: %q %v", line, err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal([]string{"delegate-protected", "run", "parent", "name", "task"})
	command := exec.CommandContext(ctx, executable, "-test.run=^TestDelegateCLIProcess$")
	command.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_DELEGATE_CHILD=1", "AGENT_COMMANDER_TEST_DELEGATE_ARGS="+string(args), "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_TOKEN=token")
	if out, err := command.CombinedOutput(); err == nil || !strings.Contains(string(out), "404") {
		t.Fatalf("old CLI response: %v %s", err, out)
	}
	mcpCommand := exec.CommandContext(ctx, executable, "-test.run=^TestMCPSubprocess$")
	mcpCommand.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_TOKEN=token", "AGENT_COMMANDER_RUN_ID=run", "AGENT_COMMANDER_WORKER_ID=parent", "AGENT_COMMANDER_ROLE=worker")
	session, err := mcp.NewClient(&mcp.Implementation{Name: "old-service-test", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: mcpCommand}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if out, err := callMCP(ctx, session, "commander_delegate_protected", map[string]string{"name": "name", "task": "task"}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("old MCP response: %v %s", err, out)
	}
	oldCommand := exec.CommandContext(ctx, oldCLI, "delegate-protected", "run", "parent", "name", "task")
	oldCommand.Env = append(os.Environ(), "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_TOKEN=token")
	if out, err := oldCommand.CombinedOutput(); err == nil {
		t.Fatalf("old CLI accepted new command: %s", out)
	}
	oldMCP := exec.CommandContext(ctx, oldCLI, "mcp")
	oldMCP.Env = append(os.Environ(), "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_TOKEN=token", "AGENT_COMMANDER_RUN_ID=run", "AGENT_COMMANDER_WORKER_ID=parent", "AGENT_COMMANDER_ROLE=worker")
	oldSession, err := mcp.NewClient(&mcp.Implementation{Name: "old-client-test", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: oldMCP}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer oldSession.Close()
	if out, err := callMCP(ctx, oldSession, "commander_delegate_protected", map[string]string{"name": "name", "task": "task"}); err == nil {
		t.Fatalf("old MCP accepted new tool: %s", out)
	}
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, "GET", "http://localhost/fixture/metrics", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var counts map[string]int
	if err := json.Unmarshal(raw, &counts); err != nil || counts["protected"] != 2 || counts["legacy"] != 0 || counts["launch"] != 0 {
		t.Fatal(fmt.Sprintf("old service counts %s: %v", raw, err))
	}
}
