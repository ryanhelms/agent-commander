package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCommitCLIImplementsAdvertisedMCPFields(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var previous []byte
	for _, role := range []string{"worker", "coordinator"} {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_SOCKET="+os.DevNull,
			"AGENT_COMMANDER_WORKER_ID=w-catalog", "AGENT_COMMANDER_RUN_ID=r-catalog", "AGENT_COMMANDER_TOKEN=catalog", "AGENT_COMMANDER_ROLE="+role, "COMMANDER_NETWORK_SOCKET="+os.DevNull)
		client := mcp.NewClient(&mcp.Implementation{Name: "commit-parity", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var schema []byte
		for tool, err := range session.Tools(ctx, nil) {
			if err != nil {
				t.Fatal(err)
			}
			if tool.Name == "commander_commit" {
				schema, err = json.Marshal(tool.InputSchema)
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		session.Close()
		if len(schema) == 0 {
			t.Fatalf("%s catalog lacks commander_commit", role)
		}
		if previous != nil && !reflect.DeepEqual(previous, schema) {
			t.Fatal("managed roles have different commit schemas")
		}
		previous = schema
	}
	var advertised struct {
		Properties           map[string]json.RawMessage `json:"properties"`
		Required             []string                   `json:"required"`
		AdditionalProperties *bool                      `json:"additionalProperties"`
	}
	if err := json.Unmarshal(previous, &advertised); err != nil {
		t.Fatal(err)
	}
	if len(advertised.Properties) != 2 || !slices.Equal(advertised.Required, []string{"files", "message"}) || advertised.AdditionalProperties == nil || *advertised.AdditionalProperties {
		t.Fatalf("changed schema: %s", previous)
	}
	var files struct {
		Type  []string `json:"type"`
		Items struct {
			Type string `json:"type"`
		} `json:"items"`
	}
	var message struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(advertised.Properties["files"], &files) != nil || !slices.Equal(files.Type, []string{"null", "array"}) || files.Items.Type != "string" || json.Unmarshal(advertised.Properties["message"], &message) != nil || message.Type != "string" {
		t.Fatalf("changed schema: %s", previous)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(previous, &schema); err != nil {
		t.Fatal(err)
	}
	validator, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	command, ok := findCommand("commit")
	if !ok || command.call == nil {
		t.Fatal("commit not registered")
	}
	t.Setenv("AGENT_COMMANDER_WORKER_ID", "w-bound")
	for _, tc := range []struct {
		args []string
		want commitInput
	}{
		{[]string{"commit", "--message", "literal $HOME `x`", "--", "--name", "a b", "$(literal)"}, commitInput{Files: []string{"--name", "a b", "$(literal)"}, Message: "literal $HOME `x`"}},
		{[]string{"commit", "--message", "", "file"}, commitInput{Files: []string{"file"}, Message: ""}},
		{[]string{"commit", "--message", "message"}, commitInput{Files: []string{}, Message: "message"}},
	} {
		call, err := command.call(tc.args)
		if err != nil || call.method != "POST" || call.path != "/v1/workers/w-bound/coding/commit" || !reflect.DeepEqual(call.input, tc.want) {
			t.Fatalf("%q: %#v (%v)", tc.args, call, err)
		}
		raw, _ := json.Marshal(call.input)
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			t.Fatal(err)
		}
		if err := validator.Validate(value); err != nil {
			t.Fatalf("CLI body %s: %v", raw, err)
		}
	}
	for _, args := range [][]string{{"commit"}, {"commit", "--message"}, {"commit", "bad", "msg"}, {"commit", "--message", "msg", "--unknown"}} {
		if _, err := command.call(args); err == nil {
			t.Errorf("accepted malformed args: %q", args)
		}
	}
	for _, worker := range []string{"", "../other"} {
		t.Setenv("AGENT_COMMANDER_WORKER_ID", worker)
		if _, err := command.call([]string{"commit", "--message", "msg", "file"}); err == nil {
			t.Errorf("accepted worker %q", worker)
		}
	}
}
