package mcpbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNetworkSubmitMCPUncertainAttemptAndCancellation(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-mcp-submit-error-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var posts atomic.Int32
	entered := make(chan struct{})
	cancelled := make(chan struct{})
	device := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/coordinator/submit" {
			fmt.Fprint(w, `{}`)
			return
		}
		posts.Add(1)
		data, _ := io.ReadAll(r.Body)
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(data, &in); err != nil {
			t.Error(err)
			return
		}
		switch in.ID {
		case "disconnect":
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			conn.Close()
		case "cancel":
			close(entered)
			<-r.Context().Done()
			close(cancelled)
		default:
			t.Errorf("unexpected id %q", in.ID)
		}
	})}
	go device.Serve(ln)
	t.Cleanup(func() { device.Close() })
	server, err := buildServer(t.Context(), localapi.New(socket, "token"), map[string]string{"AGENT_COMMANDER_WORKER_ID": "actor", "AGENT_COMMANDER_RUN_ID": "run", "AGENT_COMMANDER_TOKEN": "token", "AGENT_COMMANDER_ROLE": "coordinator", "COMMANDER_NETWORK_SOCKET": socket}, nil)
	if err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "uncertainty", Version: "1"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := func(ctx context.Context, raw string) (*mcp.CallToolResult, error) {
		return client.CallTool(ctx, &mcp.CallToolParams{Name: "commander_network_submit", Arguments: json.RawMessage(raw)})
	}
	result, err := call(t.Context(), `{"id":"disconnect","targets":[]}`)
	if err != nil || result == nil || !result.IsError || !strings.Contains(resultText(result), `"disconnect"`) || !strings.Contains(resultText(result), "may have occurred") || !strings.Contains(resultText(result), "commander_network_receipt") {
		t.Fatalf("disconnected result %+v %v", result, err)
	}
	if posts.Load() != 1 {
		t.Fatalf("unexpected retry: %d", posts.Load())
	}
	result, err = call(t.Context(), `{"id":"invalid","targets":[{"resource":"r","action":"a","payload":{"x":1,"x":2}}]}`)
	if err != nil || result == nil || !result.IsError || strings.Contains(resultText(result), "may have occurred") || posts.Load() != 1 {
		t.Fatalf("pre-dispatch failure %+v %v, posts=%d", result, err, posts.Load())
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		res, err := call(ctx, `{"id":"cancel","targets":[]}`)
		if err == nil && (res == nil || !res.IsError) {
			done <- errors.New("canceled submission succeeded")
			return
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("device did not admit request")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("client did not cancel")
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("device context did not cancel")
	}
	if posts.Load() != 2 {
		t.Fatalf("cancellation caused retry: %d", posts.Load())
	}
}
