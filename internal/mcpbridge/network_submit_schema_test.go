package mcpbridge

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentcommander/internal/localapi"
	"agentcommander/internal/networkclient"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNetworkSubmitSharedBinderMatchesRegisteredMCP(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-submit-schema-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	device := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"ok":true}`) })}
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
	client, err := mcp.NewClient(&mcp.Implementation{Name: "schema", Version: "1"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, tc := range []struct {
		name, raw string
		valid     bool
	}{
		{"valid", `{"id":"x","targets":[{"resource":"r","action":"a","payload":{"n":9007199254740993}}]}`, true},
		{"nullable targets", `{"id":"x","targets":null}`, true},
		{"missing id", `{"targets":[]}`, false},
		{"null id", `{"id":null,"targets":[]}`, false},
		{"string targets", `{"id":"x","targets":"bad"}`, false},
		{"null target", `{"id":"x","targets":[null]}`, false},
		{"missing payload", `{"id":"x","targets":[{"resource":"r","action":"a"}]}`, false},
		{"null payload", `{"id":"x","targets":[{"resource":"r","action":"a","payload":null}]}`, false},
		{"wrong resource", `{"id":"x","targets":[{"resource":null,"action":"a","payload":{}}]}`, false},
		{"unknown envelope key", `{"id":"x","targets":[],"extra":1}`, false},
		{"numeric overflow", `{"id":"x","targets":[{"resource":"r","action":"a","payload":{"n":1e400}}]}`, false},
		{"case distinct map", `{"id":"x","targets":[{"resource":"r","action":"a","payload":{"Readme":1,"README":2}}]}`, true},
		{"duplicate escaped key", `{"id":"x","targets":[{"resource":"r","action":"a","payload":{"n":1,"\u006e":2}}]}`, false},
		{"SDK nesting boundary", `{"id":"x","targets":[{"resource":"r","action":"a","payload":{"n":` + strings.Repeat("[", 994) + `0` + strings.Repeat("]", 994) + `}}]}`, true},
		{"exceeds SDK nesting", `{"id":"x","targets":[{"resource":"r","action":"a","payload":{"n":` + strings.Repeat("[", 995) + `0` + strings.Repeat("]", 995) + `}}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, bindErr := networkclient.BindSubmit(json.RawMessage(tc.raw))
			result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "commander_network_submit", Arguments: json.RawMessage(tc.raw)})
			if (bindErr == nil) != tc.valid {
				t.Fatalf("want valid=%v binder=%v", tc.valid, bindErr)
			}
			if err != nil {
				if tc.valid {
					t.Fatalf("tool: %v", err)
				}
				return
			} // Protocol-level rejection is also a refusal.
			if result == nil || (!result.IsError) != tc.valid {
				t.Fatalf("want valid=%v MCP=%+v", tc.valid, result)
			}
		})
	}
}
