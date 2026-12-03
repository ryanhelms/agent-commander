package device

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/control"
)

// This fixture uses the actual CLI and device handler with a signed in-memory
// fake relay. coordinatorPeer supplies fake Commander identity proof; it does
// not exercise the real service's admission, which has separate coverage.
func TestNetworkThreadCLIThroughDeviceAndFakeRelay(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires a temporary Unix socket and CLI build")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	var childID string
	var comments atomic.Int32
	resources := []control.Resource{
		{ID: "fixture-a", Actions: []string{"agent.ask", "thread.read", "thread.comment"}},
		{ID: "fixture-b", Actions: []string{"agent.ask", "thread.read", "thread.comment"}},
	}
	a := newRequester(t, resources, false, func(c control.Child, payload json.RawMessage) any {
		switch c.Action {
		case "agent.ask":
			childID = c.ID
			return map[string]string{"text": "answer"}
		case "thread.read":
			var body struct {
				Request string `json:"request"`
			}
			if err := json.Unmarshal(payload, &body); err != nil || body.Request != childID {
				t.Errorf("unexpected fake thread read: %s (%v)", payload, err)
			}
			return map[string]any{"request": childID, "comments": []any{}}
		case "thread.comment":
			var body struct {
				Request string `json:"request"`
				Text    string `json:"text"`
			}
			if err := json.Unmarshal(payload, &body); err != nil || body.Request != childID || body.Text != "fixture comment" {
				t.Errorf("unexpected fake thread comment: %s (%v)", payload, err)
			}
			comments.Add(1)
			return map[string]string{"id": "comment-1", "text": "fixture comment"}
		default:
			t.Errorf("unexpected fake relay action %q", c.Action)
			return nil
		}
	})
	p := coordinatorPeer(t, a)
	var initial struct{ Request string }
	p.must(t, ctx, "/tray/fanout", input{
		Targets: []Target{{Resource: "fixture-a", Action: "agent.ask"}, {Resource: "fixture-b", Action: "agent.ask"}},
		Payload: json.RawMessage(`{"text":"question"}`),
	}, &initial)
	if initial.Request == "" || childID == "" {
		t.Fatal("fake relay did not create a request")
	}
	var posts atomic.Int32
	var mode atomic.Int32 // 0 = confirmed; 1 = failed; 2 = processing
	original := a.http.Transport.(relayTransport)
	a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/submissions" {
			posts.Add(1)
		}
		if state := mode.Load(); state != 0 && r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/submissions/") {
			rec := httptest.NewRecorder()
			original.ServeHTTP(rec, r)
			var submission control.Submission
			if err := json.Unmarshal(rec.Body.Bytes(), &submission); err != nil {
				t.Error(err)
				http.Error(w, "invalid fixture receipt", http.StatusInternalServerError)
				return
			}
			for i := range submission.Children {
				if state == 1 {
					submission.Children[i].Status = "failed"
				} else {
					submission.Children[i].Status = "processing"
				}
				submission.Children[i].Result = nil
			}
			_ = json.NewEncoder(w).Encode(submission)
			return
		}
		original.ServeHTTP(w, r)
	})}

	socketDir, err := os.MkdirTemp("/tmp", "ac-thread-cli-device-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketDir) })
	socket := filepath.Join(socketDir, "device.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: p.api}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	binary := filepath.Join(t.TempDir(), "agentctl")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/agentctl")
	build.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}
	cliHome := t.TempDir()
	invoke := func(args ...string) ([]byte, error) {
		t.Helper()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Env = append(os.Environ(), "HOME="+cliHome, "AGENT_COMMANDER_HOME="+cliHome,
			"COMMANDER_NETWORK_SOCKET="+socket, "AGENT_COMMANDER_ROLE=coordinator",
			"AGENT_COMMANDER_RUN_ID="+p.run, "AGENT_COMMANDER_WORKER_ID="+p.actor,
			"AGENT_COMMANDER_TOKEN="+p.bearer)
		return cmd.CombinedOutput()
	}
	for _, args := range [][]string{{"network-thread", childID}, {"network-thread", "--text=", childID}} {
		before := posts.Load()
		out, err := invoke(args...)
		var result struct {
			OK   bool `json:"ok"`
			Data struct {
				Request  string            `json:"request"`
				Comments []json.RawMessage `json:"comments"`
			} `json:"data"`
		}
		decodeErr := json.Unmarshal(out, &result)
		if err != nil || decodeErr != nil || !result.OK || result.Data.Request != childID || result.Data.Comments == nil || len(result.Data.Comments) != 0 || posts.Load() != before+1 {
			t.Fatalf("read %v: %s (command %v, JSON %v), submissions=%d", args, out, err, decodeErr, posts.Load()-before)
		}
	}
	before := posts.Load()
	out, err := invoke("network-thread", "--text", "fixture comment", childID)
	var result struct {
		OK   bool `json:"ok"`
		Data struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		} `json:"data"`
	}
	decodeErr := json.Unmarshal(out, &result)
	if err != nil || decodeErr != nil || !result.OK || result.Data.ID != "comment-1" || result.Data.Text != "fixture comment" || posts.Load() != before+1 {
		t.Fatalf("confirmed comment: %s (command %v, JSON %v), submissions=%d", out, err, decodeErr, posts.Load()-before)
	}
	for _, tc := range []struct {
		name string
		mode int32
		want string
	}{{"failed", 1, "failed"}, {"pending", 2, "pending"}} {
		t.Run(tc.name, func(t *testing.T) {
			mode.Store(tc.mode)
			before := posts.Load()
			out, err := invoke("network-thread", "--text", "fixture comment", childID)
			if err == nil || !strings.Contains(string(out), tc.want) || !strings.Contains(string(out), "may have been posted") || posts.Load() != before+1 {
				t.Fatalf("%s comment: %s (%v), submissions=%d", tc.name, out, err, posts.Load()-before)
			}
		})
	}
	if got := comments.Load(); got != 3 {
		t.Fatalf("fake relay executed %d comments, want 3", got)
	}
}
