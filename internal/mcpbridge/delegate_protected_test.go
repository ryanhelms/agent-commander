package mcpbridge

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agentcommander/internal/localapi"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProtectedDelegateRegisteredTool(t *testing.T) {
	descriptors, err := ToolDescriptors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	var protectedSchema *jsonschema.Resolved
	for _, descriptor := range descriptors {
		if descriptor.Name != "commander_delegate_protected" {
			continue
		}
		found = true
		var schemaDoc jsonschema.Schema
		if err := json.Unmarshal(descriptor.InputSchema, &schemaDoc); err != nil {
			t.Fatal(err)
		}
		protectedSchema, err = schemaDoc.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]struct {
				Type string   `json:"type"`
				Enum []string `json:"enum"`
			} `json:"properties"`
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(descriptor.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(schema.Required, []string{"name", "task"}) || !reflect.DeepEqual(schema.Properties["kind"].Enum, []string{"", "research", "review", "coding"}) || strings.Contains(string(descriptor.InputSchema), "isolated Git worktree") {
			t.Fatalf("protected schema: %s", descriptor.InputSchema)
		}
	}
	if !found {
		t.Fatal("protected MCP tool missing")
	}
	dir, err := os.MkdirTemp("/tmp", "ac-protected-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan map[string]string, 4)
	httpServer := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/workers/parent/frontend-tools/ready" {
			fmt.Fprint(w, `{}`)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/v1/runs/run/delegations-v2" || r.Header.Get("Authorization") != "Bearer token" || r.Header.Get("Idempotency-Key") != "" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		requests <- body
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintln(w, `{"error":"protected execution is unavailable"}`)
	})}
	go httpServer.Serve(listener)
	t.Cleanup(func() { _ = httpServer.Close() })
	server, err := buildServer(t.Context(), localapi.New(socket, "token"), map[string]string{"AGENT_COMMANDER_WORKER_ID": "parent", "AGENT_COMMANDER_RUN_ID": "run", "AGENT_COMMANDER_TOKEN": "token", "AGENT_COMMANDER_ROLE": "worker", "COMMANDER_NETWORK_SOCKET": os.DevNull}, nil)
	if err != nil {
		t.Fatal(err)
	}
	side, clientSide := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), side, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "protected-test", Version: "1"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	invoke := func(raw string) *mcp.CallToolResult {
		result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "commander_delegate_protected", Arguments: json.RawMessage(raw)})
		if err != nil || result == nil || !result.IsError {
			t.Fatalf("%s result=%+v err=%v", raw, result, err)
		}
		return result
	}
	result := invoke(`{"name":"n","task":"t","client":"","kind":"review","idempotency_key":"a,b"}`)
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(content.Text, "503") || !strings.Contains(content.Text, "protected execution is unavailable") || !strings.Contains(content.Text, "reconcile before retrying") {
		t.Fatalf("lost service refusal: %+v", result)
	}
	want := map[string]string{"name": "n", "task": "t", "parent_id": "parent", "kind": "review", "idempotency_key": "a,b"}
	if got := <-requests; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for _, raw := range []string{`{"name":"n","task":"t","client":null}`, `{"name":"n","task":"t","Name":"x"}`, `{"name":"n","task":"t","name":"x"}`, `{"name":"n","task":"t","parent_id":"other"}`, `{"name":"n","task":"t","kind":"other"}`, `{"name":"\ud800","task":"t"}`, "{\"name\":\"" + string([]byte{0xff}) + "\",\"task\":\"t\"}"} {
		invoke(raw)
	}
	for _, raw := range []string{`{"name":"\u00a0","task":"t"}`, `{"name":"n","task":"\u00a0"}`, `{"name":"n","task":"t","idempotency_key":"` + strings.Repeat("é", 129) + `"}`} {
		var value any
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal(err)
		}
		if err := protectedSchema.Validate(value); err != nil {
			t.Fatalf("advertised MCP schema no longer overaccepts %s: %v", raw, err)
		}
		invoke(raw)
	}
	select {
	case req := <-requests:
		t.Fatalf("invalid request dispatched: %v", req)
	default:
	}
	invoke(`{"name":"\ufffd","task":"t"}`)
	if got := <-requests; got["name"] != "�" {
		t.Fatalf("valid replacement character changed: %v", got)
	}
}

func TestProtectedDelegateManagedIdentityPreservesRawValues(t *testing.T) {
	bad := string([]byte{0xff})
	for _, tc := range []struct {
		name, run, actor, tool, wantPath, wantParent string
		wantDispatch                                 bool
	}{
		{"protected Unicode", "run-é", "worker-é", "commander_delegate_protected", "/v1/runs/run-%C3%A9/delegations-v2", "worker-é", true},
		{"protected invalid actor", "run", "worker-" + bad, "commander_delegate_protected", "", "", false},
		{"protected invalid run", "run-" + bad, "worker", "commander_delegate_protected", "", "", false},
		{"legacy Unicode unchanged", "run-é", "worker-é", "commander_delegate", "/v1/runs/run-%C3%A9/workers", "worker-%C3%A9", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := os.MkdirTemp("/tmp", "ac-protected-id-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			socket := filepath.Join(dir, "s.sock")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			type observed struct{ path, parent string }
			requests := make(chan observed, 2)
			httpServer := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/frontend-tools/ready") {
					_, _ = fmt.Fprint(w, `{}`)
					return
				}
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				requests <- observed{r.URL.EscapedPath(), body["parent_id"]}
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = fmt.Fprint(w, `{"error":"unavailable"}`)
			})}
			go httpServer.Serve(listener)
			t.Cleanup(func() { _ = httpServer.Close() })
			server, err := buildServer(t.Context(), localapi.New(socket, "token"), map[string]string{"AGENT_COMMANDER_WORKER_ID": tc.actor, "AGENT_COMMANDER_RUN_ID": tc.run, "AGENT_COMMANDER_TOKEN": "token", "AGENT_COMMANDER_ROLE": "worker", "COMMANDER_NETWORK_SOCKET": os.DevNull}, nil)
			if err != nil {
				t.Fatal(err)
			}
			side, clientSide := mcp.NewInMemoryTransports()
			ss, err := server.Connect(t.Context(), side, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ss.Close()
			client, err := mcp.NewClient(&mcp.Implementation{Name: "identity-test", Version: "1"}, nil).Connect(t.Context(), clientSide, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.tool, Arguments: map[string]string{"name": "n", "task": "t"}})
			if err != nil || result == nil || !result.IsError {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if tc.wantDispatch {
				got := <-requests
				if got.path != tc.wantPath || got.parent != tc.wantParent {
					t.Fatalf("request=%+v want path=%s parent=%s", got, tc.wantPath, tc.wantParent)
				}
			} else {
				select {
				case got := <-requests:
					t.Fatalf("invalid managed identity dispatched: %+v", got)
				default:
				}
			}
		})
	}
}
