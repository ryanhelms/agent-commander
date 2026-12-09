package mcpbridge

import (
	"context"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/agentsoperations"
	"agentcommander/internal/localapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProtectedDelegateMCPBodySizeMemory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	server := mcp.NewServer(&mcp.Implementation{Name: "size-fixture", Version: "1"}, nil)
	// A zero client cannot dial. Its distinct error would expose an accidental
	// transport attempt; registration itself makes no readiness call.
	registerCoreTools(server, &localapi.Client{}, "/v1/runs/run", "/v1/workers/parent", "parent", "run", "parent", false)
	serverSide, clientSide := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "size-client", Version: "1"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	// Decoded length is below 1 MiB, while JSON's escaped form exceeds it.
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: agentsoperations.ProtectedDelegateMCPName, Arguments: map[string]string{"name": "n", "task": strings.Repeat("<", (1<<20)/6)}})
	if err != nil || result == nil || !result.IsError || len(result.Content) != 1 {
		t.Fatalf("result=%+v error=%v", result, err)
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(text.Text, "exceeds 1 MiB") || !strings.Contains(text.Text, "no request sent") || strings.Contains(text.Text, "uninitialized") {
		t.Fatalf("unexpected refusal: %+v", result.Content)
	}
}
