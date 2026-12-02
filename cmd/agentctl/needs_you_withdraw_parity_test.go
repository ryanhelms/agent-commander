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

// The default suite checks the live MCP server and registered CLI adapter,
// without requiring a running Commander service.
func TestWithdrawQuestionCLIImplementsAdvertisedMCPFields(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
	cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_SOCKET="+os.DevNull,
		"AGENT_COMMANDER_WORKER_ID=w-catalog", "AGENT_COMMANDER_RUN_ID=r-catalog", "AGENT_COMMANDER_TOKEN=catalog", "AGENT_COMMANDER_ROLE=worker")
	client := mcp.NewClient(&mcp.Implementation{Name: "withdraw-parity", Version: "1"}, nil)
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
		if tool.Name != "commander_withdraw_question" {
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
		t.Fatal("managed MCP server did not advertise commander_withdraw_question")
	}
	if len(schema.Properties) != 1 || schema.Properties["request_id"] == nil || !slices.Equal(schema.Required, []string{"request_id"}) {
		t.Fatalf("MCP withdrawal fields changed without CLI parity: %+v", schema)
	}
	var property struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(schema.Properties["request_id"], &property); err != nil || property.Type != "string" {
		t.Fatalf("MCP request_id no longer accepts a string: %s", schema.Properties["request_id"])
	}
	command, ok := findCommand("withdraw-question")
	if !ok || command.call == nil {
		t.Fatal("withdraw-question CLI handler is not registered")
	}
	t.Setenv("AGENT_COMMANDER_WORKER_ID", "w-bound")
	call, err := command.call([]string{"withdraw-question", "q-exact"})
	if err != nil || call.method != "POST" || call.path != "/v1/workers/w-bound/questions/q-exact/withdraw" {
		t.Fatalf("wrong worker or request binding: %#v (%v)", call, err)
	}
	for _, args := range [][]string{{"withdraw-question"}, {"withdraw-question", ""}, {"withdraw-question", "../q"}, {"withdraw-question", "q", "extra"}} {
		if _, err := command.call(args); err == nil {
			t.Errorf("accepted invalid request arguments %q", args)
		}
	}
	for _, worker := range []string{"", "../other"} {
		t.Setenv("AGENT_COMMANDER_WORKER_ID", worker)
		if _, err := command.call([]string{"withdraw-question", "q-exact"}); err == nil {
			t.Errorf("accepted invalid managed worker ID %q", worker)
		}
	}
}
