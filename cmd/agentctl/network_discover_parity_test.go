package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNetworkDiscoverCLIImplementsAdvertisedMCPFields(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"coordinator", "worker"} {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_SOCKET="+os.DevNull, "COMMANDER_NETWORK_SOCKET="+os.DevNull,
			"AGENT_COMMANDER_WORKER_ID=w-catalog", "AGENT_COMMANDER_RUN_ID=r-catalog", "AGENT_COMMANDER_TOKEN=catalog", "AGENT_COMMANDER_ROLE="+role)
		client := mcp.NewClient(&mcp.Implementation{Name: "network-discovery-parity", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var schema []byte
		for tool, err := range session.Tools(ctx, nil) {
			if err != nil {
				t.Fatal(err)
			}
			if tool.Name == "commander_network_discover" {
				schema, err = json.Marshal(tool.InputSchema)
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		session.Close()
		if role == "worker" && len(schema) != 0 {
			t.Fatalf("worker catalog exposes discovery: %s", schema)
		}
		if role == "coordinator" {
			var spec struct {
				Type                 string         `json:"type"`
				Properties           map[string]any `json:"properties"`
				Required             []string       `json:"required"`
				AdditionalProperties *bool          `json:"additionalProperties"`
			}
			if len(schema) == 0 || json.Unmarshal(schema, &spec) != nil || spec.Type != "object" || len(spec.Properties) != 0 || len(spec.Required) != 0 || spec.AdditionalProperties == nil || *spec.AdditionalProperties {
				t.Fatalf("changed discovery schema: %s", schema)
			}
		}
	}
	cmd, ok := findCommand("network-discover")
	if !ok || cmd.run == nil {
		t.Fatal("network discovery CLI not registered")
	}
}
