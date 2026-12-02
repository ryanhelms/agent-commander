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

// The real MCP catalogs are the source of the CLI's result field contract.
func TestResultCLIImplementsAdvertisedMCPFields(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var previous []byte
	for _, role := range []string{"worker", "coordinator"} {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPSubprocess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TEST_MCP_CHILD=1", "AGENT_COMMANDER_SOCKET="+os.DevNull,
			"AGENT_COMMANDER_WORKER_ID=w-catalog", "AGENT_COMMANDER_RUN_ID=r-catalog", "AGENT_COMMANDER_TOKEN=catalog", "AGENT_COMMANDER_ROLE="+role)
		client := mcp.NewClient(&mcp.Implementation{Name: "result-parity", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var schema json.RawMessage
		for tool, err := range session.Tools(ctx, nil) {
			if err != nil {
				t.Fatal(err)
			}
			if tool.Name == "commander_result" {
				schema, err = json.Marshal(tool.InputSchema)
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		session.Close()
		if len(schema) == 0 {
			t.Fatalf("%s MCP catalog lacks commander_result", role)
		}
		if previous != nil && !reflect.DeepEqual(previous, []byte(schema)) {
			t.Fatal("managed roles advertise different result schemas")
		}
		previous = schema
	}
	var advertised struct {
		Properties           map[string]json.RawMessage `json:"properties"`
		Required             []string                   `json:"required"`
		AdditionalProperties bool                       `json:"additionalProperties"`
	}
	if err := json.Unmarshal(previous, &advertised); err != nil {
		t.Fatal(err)
	}
	if len(advertised.Properties) != 3 || !slices.Equal(advertised.Required, []string{"result"}) || advertised.AdditionalProperties {
		t.Fatalf("changed MCP result fields: %s", previous)
	}
	for _, name := range []string{"result", "revision"} {
		var property struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(advertised.Properties[name], &property); err != nil || property.Type != "string" {
			t.Fatalf("invalid MCP field %s", name)
		}
	}
	var tests struct {
		Type  []string `json:"type"`
		Items struct {
			Type       string `json:"type"`
			Properties map[string]struct {
				Type string `json:"type"`
			} `json:"properties"`
			Required             []string `json:"required"`
			AdditionalProperties bool     `json:"additionalProperties"`
		} `json:"items"`
	}
	if err := json.Unmarshal(advertised.Properties["tests"], &tests); err != nil || !slices.Equal(tests.Type, []string{"null", "array"}) || tests.Items.Type != "object" || tests.Items.AdditionalProperties || len(tests.Items.Properties) != 2 || tests.Items.Properties["command"].Type != "string" || tests.Items.Properties["outcome"].Type != "string" || !slices.Equal(tests.Items.Required, []string{"command", "outcome"}) {
		t.Fatalf("changed test evidence schema: %s (%v)", advertised.Properties["tests"], err)
	}
	var contract jsonschema.Schema
	if err := json.Unmarshal(previous, &contract); err != nil {
		t.Fatal(err)
	}
	validator, err := contract.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	command, ok := findCommand("result")
	if !ok || command.call == nil {
		t.Fatal("result command is not registered")
	}
	t.Setenv("AGENT_COMMANDER_WORKER_ID", "w-bound")
	cases := []struct {
		args []string
		want resultInput
	}{
		{[]string{"result", "literal $HOME", "and `quotes`"}, resultInput{Result: "literal $HOME and `quotes`"}},
		{[]string{"result", "--revision", "revision-1", "--test", "go test ./...", "passed", "--test", "", "", "--", "--literal $(value)"}, resultInput{Result: "--literal $(value)", Revision: "revision-1", Tests: []resultTest{{"go test ./...", "passed"}, {"", ""}}}},
		{[]string{"result", "--test", "--command", "--outcome", "--revision", "", ""}, resultInput{Result: "", Tests: []resultTest{{"--command", "--outcome"}}}},
	}
	for _, tc := range cases {
		call, err := command.call(tc.args)
		if err != nil {
			t.Fatalf("%q: %v", tc.args, err)
		}
		input, ok := call.input.(resultInput)
		if !ok || call.method != "POST" || call.path != "/v1/workers/w-bound/result" || !reflect.DeepEqual(input, tc.want) {
			t.Fatalf("%q produced %#v", tc.args, call)
		}
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			t.Fatal(err)
		}
		if err := validator.Validate(value); err != nil {
			t.Fatalf("CLI output violates MCP schema: %s: %v", raw, err)
		}
	}
	for _, args := range [][]string{{"result"}, {"result", "--"}, {"result", "--revision"}, {"result", "--revision", "r"}, {"result", "--revision", "a", "--revision", "b", "x"}, {"result", "--test", "cmd"}, {"result", "--test", "cmd", "pass"}, {"result", "--unknown", "x"}} {
		if _, err := command.call(args); err == nil {
			t.Errorf("accepted invalid arguments %q", args)
		}
	}
	for _, worker := range []string{"", "../other"} {
		t.Setenv("AGENT_COMMANDER_WORKER_ID", worker)
		if _, err := command.call([]string{"result", "done"}); err == nil {
			t.Errorf("accepted invalid worker %q", worker)
		}
	}
}
