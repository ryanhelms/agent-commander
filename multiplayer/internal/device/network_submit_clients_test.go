package device

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/control"
)

// Real agentctl and managed MCP talk to the actual device handler; the
// coordinator proof and signed relay are disposable local test fixtures.
func TestNetworkSubmitCLIAndMCPAgainstDevice(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires a local CLI build and Unix socket")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	var deliveries atomic.Int32
	payloads := make(chan string, 4)
	agent := newRequester(t, []control.Resource{{ID: "shared", Actions: []string{"agent.ask"}}}, false, func(_ control.Child, payload json.RawMessage) any {
		deliveries.Add(1)
		payloads <- string(payload)
		return map[string]string{"answer": "ok"}
	})
	// Model the relay's idempotent acceptance by submission ID. The shared
	// newRequester fixture otherwise invokes its callback for every POST.
	base := agent.http.Transport.(relayTransport)
	var relayMu sync.Mutex
	accepted := map[string][]byte{}
	agent.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/submissions" {
			base.ServeHTTP(w, r)
			return
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(data, &in); err != nil {
			t.Error(err)
			return
		}
		relayMu.Lock()
		defer relayMu.Unlock()
		if reply, ok := accepted[in.ID]; ok {
			_, _ = w.Write(reply)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		recorder := httptest.NewRecorder()
		base.ServeHTTP(recorder, r)
		if recorder.Code == http.StatusOK {
			accepted[in.ID] = bytes.Clone(recorder.Body.Bytes())
		}
		w.WriteHeader(recorder.Code)
		_, _ = w.Write(recorder.Body.Bytes())
	})}
	peer, commanderSocket := startPilotCommander(t, "submit-clients")
	agent.cfg.CommanderSocket = commanderSocket
	peer.api = agent.Handler()
	dir, err := os.MkdirTemp("/tmp", "ac-submit-device-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "network.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: peer.api}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "agentctl")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "./cmd/agentctl")
	build.Dir = root
	build.Env = append(os.Environ(), "GOWORK="+filepath.Join(root, "go.work"), "GOPROXY=off", "GOSUMDB=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %s %v", out, err)
	}
	env := append(os.Environ(), "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+commanderSocket, "COMMANDER_NETWORK_SOCKET="+socket, "AGENT_COMMANDER_ROLE=coordinator", "AGENT_COMMANDER_RUN_ID="+peer.run, "AGENT_COMMANDER_WORKER_ID="+peer.actor, "AGENT_COMMANDER_TOKEN="+peer.bearer)
	cli := func(body string) (string, error) {
		cmd := exec.CommandContext(ctx, binary, "network-submit")
		cmd.Env = env
		cmd.Stdin = strings.NewReader(body)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	mcp := exec.CommandContext(ctx, binary, "mcp")
	mcp.Env = env
	input, err := mcp.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := mcp.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	mcp.Stderr = &stderr
	if err := mcp.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { input.Close(); mcp.Wait() }()
	scan := bufio.NewScanner(output)
	scan.Buffer(make([]byte, 4096), 4<<20)
	send := func(line string) {
		t.Helper()
		if _, err := fmt.Fprintln(input, line); err != nil {
			t.Fatal(err)
		}
	}
	read := func(id float64) map[string]any {
		t.Helper()
		for scan.Scan() {
			var msg map[string]any
			if err := json.Unmarshal(scan.Bytes(), &msg); err != nil {
				t.Fatal(err)
			}
			if msg["id"] == id {
				return msg
			}
		}
		t.Fatalf("MCP ended: %v %s", scan.Err(), stderr.String())
		return nil
	}
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	if reply := read(1); reply["error"] != nil {
		t.Fatalf("initialize: %v", reply)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	invoke := func(id int, body string) {
		t.Helper()
		send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"commander_network_submit","arguments":%s}}`, id, body))
		reply := read(float64(id))
		result, ok := reply["result"].(map[string]any)
		if !ok || result["isError"] == true {
			t.Fatalf("MCP submit: %v", reply)
		}
	}
	makeInput := func(id, number string) string {
		return fmt.Sprintf(`{"id":%q,"targets":[{"resource":"shared","action":"agent.ask","payload":{"n":%s}}]}`, id, number)
	}
	// Existing journals retain the rounded intent from old MCP clients.
	peer.must(t, ctx, "/coordinator/submit", Submit{ID: "legacy", Targets: []Target{{Resource: "shared", Action: "agent.ask", Payload: json.RawMessage(`{"n":9007199254740992}`)}}}, nil)
	if got := <-payloads; got != `{"n":9007199254740992}` {
		t.Fatalf("seeded payload: %s", got)
	}
	changed := makeInput("legacy", "9007199254740993")
	if out, err := cli(changed); err == nil || !strings.Contains(out, "different intent") {
		t.Fatalf("legacy CLI conflict: %s %v", out, err)
	}
	send(fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"commander_network_submit","arguments":%s}}`, changed))
	conflict := read(4)
	conflictResult, ok := conflict["result"].(map[string]any)
	if !ok || conflictResult["isError"] != true {
		t.Fatalf("legacy MCP conflict: %v", conflict)
	}
	receiptCLI := exec.CommandContext(ctx, binary, "network-receipt", "legacy")
	receiptCLI.Env = env
	if out, err := receiptCLI.CombinedOutput(); err != nil || !bytes.Contains(out, []byte(`"id":"legacy"`)) {
		t.Fatalf("legacy CLI receipt: %s %v", out, err)
	}
	first := makeInput("from-cli", "9007199254740993")
	second := makeInput("from-mcp", "0.1234567890123456789")
	if out, err := cli(first); err != nil {
		t.Fatalf("CLI: %s %v", out, err)
	}
	invoke(2, first)
	invoke(3, second)
	if out, err := cli(second); err != nil {
		t.Fatalf("CLI retry: %s %v", out, err)
	}
	if got := <-payloads; got != `{"n":9007199254740993}` {
		t.Fatalf("integer changed: %s", got)
	}
	if got := <-payloads; got != `{"n":0.1234567890123456789}` {
		t.Fatalf("decimal changed: %s", got)
	}
	if deliveries.Load() != 3 {
		t.Fatalf("retry duplicated delivery: %d", deliveries.Load())
	}
	for _, id := range []string{"from-cli", "from-mcp"} {
		var receipt struct {
			ID       string `json:"id"`
			Children []struct {
				ID string `json:"id"`
			} `json:"children"`
		}
		peer.must(t, ctx, "/coordinator/receipt", map[string]string{"id": id}, &receipt)
		if receipt.ID != id || len(receipt.Children) != 1 || receipt.Children[0].ID == "" {
			t.Fatalf("receipt: %+v", receipt)
		}
	}
}
