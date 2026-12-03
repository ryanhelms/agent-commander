//go:build commander_inmemory_test

package mcpbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/agentsoperations"
	"agentcommander/internal/localapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProtectedDelegateMCPUnicodeRunPathMemory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	type request struct{ path, parent, authorization string }
	requests := make(chan request, 2)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/frontend-tools/ready") {
			_, _ = fmt.Fprint(w, `{}`)
			return
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		requests <- request{r.URL.EscapedPath(), body["parent_id"], r.Header.Get("Authorization")}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprintln(w, `{"error":"protected execution is unavailable"}`)
	})
	api := localapi.NewMemoryClientForTest(handler, "worker-token")
	env := map[string]string{"AGENT_COMMANDER_WORKER_ID": "worker-é", "AGENT_COMMANDER_RUN_ID": "run-é", "AGENT_COMMANDER_TOKEN": "worker-token", "AGENT_COMMANDER_ROLE": "worker"}
	server, err := buildServer(ctx, api, env, nil)
	if err != nil {
		t.Fatal(err)
	}
	serverSide, clientSide := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "path-test", Version: "1"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: agentsoperations.ProtectedDelegateMCPName, Arguments: map[string]string{"name": "reader", "task": "review"}})
	if err != nil || result == nil || !result.IsError {
		t.Fatalf("protected refusal: result=%+v err=%v", result, err)
	}
	select {
	case got := <-requests:
		want := request{"/v1/runs/run-%C3%A9/delegations-v2", "worker-é", "Bearer worker-token"}
		if got != want {
			t.Fatalf("request=%+v want=%+v", got, want)
		}
	case <-ctx.Done():
		t.Fatal("protected request was not observed")
	}
	select {
	case got := <-requests:
		t.Fatalf("unexpected additional request: %+v", got)
	default:
	}
	badEnv := map[string]string{"AGENT_COMMANDER_WORKER_ID": "worker", "AGENT_COMMANDER_RUN_ID": "run/workers?", "AGENT_COMMANDER_TOKEN": "worker-token"}
	if _, err := buildServer(ctx, api, badEnv, nil); err == nil {
		t.Fatal("invalid managed run ID was accepted")
	}
}
