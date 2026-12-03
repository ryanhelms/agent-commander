package mcpbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"agentcommander/internal/localapi"
	"agentcommander/internal/networkclient"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNetworkSubmitRegisteredToolPreservesNumbersAndReceipts(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-submit-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "device.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var submits, receipts atomic.Int32
	captured := make(chan string, 4)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/frontend-tools/ready") {
			fmt.Fprint(w, `{}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("X-Commander-Run") != "run-1" || r.Header.Get("X-Commander-Worker") != "actor-1" {
			t.Error("missing coordinator proof")
			http.Error(w, `{"error":"denied"}`, 403)
			return
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		switch r.URL.Path {
		case "/coordinator/submit":
			submits.Add(1)
			captured <- string(data)
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(data, &in); err != nil {
				t.Error(err)
				return
			}
			if in.ID == "legacy" {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":"submission id already binds a different intent"}`)
				return
			}
			fmt.Fprintf(w, `{"ok":true,"data":{"id":%q,"state":"accepted"}}`, in.ID)
		case "/coordinator/receipt":
			receipts.Add(1)
			if string(data) != `{"id":"legacy"}` {
				t.Errorf("receipt body = %s", data)
			}
			fmt.Fprint(w, `{"ok":true,"data":{"id":"legacy","state":"accepted"}}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.Error(w, "unexpected", 404)
		}
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	bridge, err := buildServer(t.Context(), localapi.New(socket, "test-token"), map[string]string{"AGENT_COMMANDER_WORKER_ID": "actor-1", "AGENT_COMMANDER_RUN_ID": "run-1", "AGENT_COMMANDER_TOKEN": "test-token", "AGENT_COMMANDER_ROLE": "coordinator", "COMMANDER_NETWORK_SOCKET": socket}, nil)
	if err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := bridge.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := func(name string, raw string) *mcp.CallToolResult {
		t.Helper()
		res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: json.RawMessage(raw)})
		if err != nil || res == nil {
			t.Fatalf("%s: %+v %v", name, res, err)
		}
		return res
	}
	args := `{"id":"new","targets":[{"resource":"shared","action":"example","payload":{"n":9007199254740993,"nested":[0.1234567890123456789012345,1e-15]}}]}`
	if res := call("commander_network_submit", args); res.IsError {
		t.Fatalf("submit: %+v", res)
	}
	got := <-captured
	if !strings.Contains(got, `"n":9007199254740993`) || !strings.Contains(got, `0.1234567890123456789012345`) || !strings.Contains(got, `1e-15`) {
		t.Fatalf("numeric input changed: %s", got)
	}
	const actionPayloadPrefix = `{"text":"`
	const actionPayloadSuffix = `"}`
	largeText := strings.Repeat("x", (128<<10)-len(actionPayloadPrefix)-len(actionPayloadSuffix))
	large := `{"id":"large","targets":[{"resource":"shared","action":"example","payload":` + actionPayloadPrefix + largeText + actionPayloadSuffix + `}]}`
	if res := call("commander_network_submit", large); res.IsError {
		t.Fatalf("128 KiB payload rejected: %+v", res)
	}
	if body := <-captured; !strings.Contains(body, largeText) {
		t.Fatal("large payload changed")
	}
	caseKeys := `{"id":"case-keys","targets":[{"resource":"shared","action":"git.commit","payload":{"files":{"Readme":"one","README":"two"}}}]}`
	if res := call("commander_network_submit", caseKeys); res.IsError {
		t.Fatalf("case-distinct payload keys rejected: %+v", res)
	}
	if body := <-captured; !strings.Contains(body, `"Readme":"one"`) || !strings.Contains(body, `"README":"two"`) {
		t.Fatalf("case-distinct keys lost: %s", body)
	}
	legacy := strings.Replace(args, `"id":"new"`, `"id":"legacy"`, 1)
	res := call("commander_network_submit", legacy)
	if !res.IsError || !strings.Contains(resultText(res), "different intent") {
		t.Fatalf("legacy conflict: %+v", res)
	}
	<-captured
	if submits.Load() != 4 {
		t.Fatalf("automatic retry detected: %d submissions", submits.Load())
	}
	if res := call("commander_network_receipt", `{"id":"legacy"}`); res.IsError || !strings.Contains(resultText(res), `"id":"legacy"`) {
		t.Fatalf("receipt: %+v", res)
	}
	if receipts.Load() != 1 || submits.Load() != 4 {
		t.Fatalf("unexpected receipt/submission calls: %d/%d", receipts.Load(), submits.Load())
	}
	for _, raw := range []string{
		`{"id":"x","targets":[{"resource":"r","action":"a","payload":{"n":1,"\u006e":2}}]}`,
		`{"ID":"x","targets":[{"resource":"r","action":"a","payload":{}}]}`,
		`{"id":"x","targets":[{"resource":"r","action":"a","payload":{"text":"` + strings.Repeat("x", 1<<20) + `"}}]}`,
		`{"id":"x","targets":[{"resource":"r","action":"a","payload":{"n":1e400}}]}`, // SDK float64 validation rejects overflow before our handler.
	} {
		if res := call("commander_network_submit", raw); !res.IsError {
			t.Fatalf("ambiguous input accepted: %+v", res)
		}
	}
	if submits.Load() != 4 {
		t.Fatalf("invalid input reached device: %d", submits.Load())
	}
}

func TestNetworkSubmitAdvertisedSchemaAndRoleUnchanged(t *testing.T) {
	ds, err := ToolDescriptors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var found *ToolDescriptor
	for i := range ds {
		if ds[i].Name == "commander_network_submit" {
			found = &ds[i]
		}
	}
	if found == nil || !reflect.DeepEqual(found.Roles, []string{"coordinator"}) {
		t.Fatalf("submit roles: %+v", found)
	}
	var baseline struct {
		MCP []struct {
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input_schema"`
		} `json:"mcp"`
	}
	data, err := os.ReadFile("../../cmd/agentctl/testdata/operation-inventory.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &baseline); err != nil {
		t.Fatal(err)
	}
	for _, item := range baseline.MCP {
		if item.Name == found.Name {
			var a, b any
			if json.Unmarshal(found.InputSchema, &a) != nil || json.Unmarshal(item.Input, &b) != nil || !reflect.DeepEqual(a, b) {
				t.Fatal("submit schema changed")
			}
			return
		}
	}
	t.Fatal("submit missing from inventory baseline")
}

func resultText(result *mcp.CallToolResult) string {
	var text strings.Builder
	for _, content := range result.Content {
		if item, ok := content.(*mcp.TextContent); ok {
			text.WriteString(item.Text)
		}
	}
	return text.String()
}

func TestNetworkSubmitValidatorAllowsFittingEncodedRequests(t *testing.T) {
	prefix := `{"id":"x","targets":[{"resource":"r","action":"a","payload":{"data":"`
	suffix := `"}}]}`
	samples := []string{
		prefix + strings.Repeat("x", 128<<10) + suffix,
		prefix + strings.Repeat(`\u0061`, 180000) + suffix,
		`{"id":"x",` + strings.Repeat(" ", 1<<20) + `"targets":[{"resource":"r","action":"a","payload":{"emoji":"\ud83e\udd8a","n":9007199254740993}}]}`,
		prefix + strings.Repeat("x", (1<<20)-len(prefix)-len(suffix)) + suffix,
	}
	for _, raw := range samples {
		var input networkSubmit
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&input); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		if len(encoded) > 1<<20 {
			t.Fatalf("invalid fixture encodes to %d", len(encoded))
		}
		if _, err := networkclient.BindSubmit(json.RawMessage(raw)); err != nil {
			t.Fatalf("rejected submission of %d encoded bytes: %v", len(encoded), err)
		}
	}
}
