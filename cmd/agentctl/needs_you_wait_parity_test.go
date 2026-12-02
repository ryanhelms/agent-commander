package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWaitCLIImplementsAdvertisedMCPFields(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_SOCKET="+os.DevNull,
		"AGENT_COMMANDER_WORKER_ID=w-catalog", "AGENT_COMMANDER_RUN_ID=r-catalog", "AGENT_COMMANDER_TOKEN=catalog", "AGENT_COMMANDER_ROLE=worker")
	client := mcp.NewClient(&mcp.Implementation{Name: "wait-parity", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	found := false
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name != "commander_wait" {
			continue
		}
		found = true
		data, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
	}
	if !found {
		t.Fatal("managed MCP server did not advertise commander_wait")
	}
	if len(schema.Properties) != 2 || !slices.Equal(schema.Required, []string{"request_id"}) {
		t.Fatalf("MCP wait fields changed without CLI parity: %+v", schema)
	}
	for name, want := range map[string]string{"request_id": "string", "timeout_seconds": "integer"} {
		var property struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(schema.Properties[name], &property); err != nil || property.Type != want {
			t.Errorf("MCP wait field %q differs: %s", name, schema.Properties[name])
		}
	}
	command, ok := findCommand("wait")
	if !ok || command.run == nil {
		t.Fatal("wait CLI handler is not registered")
	}
	for _, tc := range []struct {
		args    []string
		request string
		seconds int
	}{
		{[]string{"wait", "q-1"}, "q-1", 0},
		{[]string{"wait", "--timeout-seconds", "-1", "q-negative"}, "q-negative", -1},
		{[]string{"wait", "--timeout-seconds", "46", "q-large"}, "q-large", 46},
		{[]string{"wait", "--", "--timeout-seconds"}, "--timeout-seconds", 0},
	} {
		request, seconds, err := waitArguments(tc.args)
		if err != nil || request != tc.request || seconds != tc.seconds {
			t.Errorf("wait arguments %q yielded %q %d (%v)", tc.args, request, seconds, err)
		}
	}
	for _, args := range [][]string{{"wait"}, {"wait", "--timeout-seconds"}, {"wait", "--timeout-seconds", "1.5", "q"}, {"wait", "--timeout-seconds", "1"}, {"wait", "../q"}, {"wait", "q", "extra"}} {
		if _, _, err := waitArguments(args); err == nil {
			t.Errorf("accepted invalid wait arguments %q", args)
		}
	}
}
