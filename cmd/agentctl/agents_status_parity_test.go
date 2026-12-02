package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"agentcommander/internal/agents"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestStatusCLIImplementsAdvertisedMCPFields(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var previous []byte
	for _, role := range []string{"worker", "coordinator"} {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_SOCKET="+os.DevNull, "COMMANDER_NETWORK_SOCKET="+os.DevNull,
			"AGENT_COMMANDER_WORKER_ID=w-catalog", "AGENT_COMMANDER_RUN_ID=r-catalog", "AGENT_COMMANDER_TOKEN=catalog", "AGENT_COMMANDER_ROLE="+role)
		client := mcp.NewClient(&mcp.Implementation{Name: "status-parity", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var raw []byte
		for tool, err := range session.Tools(ctx, nil) {
			if err != nil {
				t.Fatal(err)
			}
			if tool.Name == "commander_status" {
				raw, err = json.Marshal(tool.InputSchema)
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		session.Close()
		if len(raw) == 0 || (previous != nil && !reflect.DeepEqual(previous, raw)) {
			t.Fatalf("missing or inconsistent status schema for %s: %s", role, raw)
		}
		previous = raw
	}
	var advertised struct {
		Properties map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
		Required             []string `json:"required"`
		AdditionalProperties *bool    `json:"additionalProperties"`
	}
	if err := json.Unmarshal(previous, &advertised); err != nil {
		t.Fatal(err)
	}
	if len(advertised.Properties) != 2 || advertised.Properties["wait_seconds"].Type != "integer" || advertised.Properties["wait_for_workers"].Type != "boolean" || len(advertised.Required) != 0 || advertised.AdditionalProperties == nil || *advertised.AdditionalProperties {
		t.Fatalf("changed status schema: %s", previous)
	}
	if advertised.Properties["wait_seconds"].Description != "wait up to 30 seconds for a meaningful run change; zero returns immediately" || advertised.Properties["wait_for_workers"].Description != "when waiting for your delegated workers, return immediately if all their current turns have ended" {
		t.Fatalf("changed status schema descriptions: %s", previous)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(previous, &schema); err != nil {
		t.Fatal(err)
	}
	validator, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	cmd, ok := findCommand("status")
	if !ok || cmd.run == nil {
		t.Fatal("managed status command not registered")
	}
	for _, tc := range []struct {
		args []string
		want agents.StatusInput
	}{
		{nil, agents.StatusInput{}},
		{[]string{"--wait-seconds", "-5"}, agents.StatusInput{Seconds: -5}},
		{[]string{"--wait-for-workers", "--wait-seconds", "60"}, agents.StatusInput{Seconds: 60, WaitForWorkers: true}},
	} {
		got, err := statusOptions(tc.args)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%q: %#v (%v)", tc.args, got, err)
		}
		raw, _ := json.Marshal(got)
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			t.Fatal(err)
		}
		if err := validator.Validate(value); err != nil {
			t.Fatalf("CLI input violates schema %s: %v", raw, err)
		}
	}
	for _, args := range [][]string{{"--wait-seconds"}, {"--wait-seconds", "bad"}, {"--wait-seconds", "1", "--wait-seconds", "2"}, {"--wait-for-workers", "--wait-for-workers"}, {"--unknown"}} {
		if _, err := statusOptions(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}
