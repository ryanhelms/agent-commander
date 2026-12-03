package mcpbridge

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestToolDescriptorsPreserveAdvertisedOutputSchemas(t *testing.T) {
	input := json.RawMessage(`{"type":"object"}`)
	output := json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`)
	tool := &mcp.Tool{Name: "example", InputSchema: input, OutputSchema: output}
	roles := []string{"coordinator", "worker"}
	descriptors, err := mergeToolDescriptors(roles, map[string][]*mcp.Tool{
		"coordinator": {tool, {Name: "no_output", InputSchema: input}}, "worker": {tool},
	})
	if err != nil || len(descriptors) != 2 {
		t.Fatalf("catalog: %+v, %v", descriptors, err)
	}
	if !json.Valid(descriptors[0].OutputSchema) || !slices.Equal(descriptors[0].Roles, roles) || len(descriptors[1].OutputSchema) != 0 {
		t.Fatalf("output schema or absence lost: %+v", descriptors)
	}
	different := &mcp.Tool{Name: "example", InputSchema: input, OutputSchema: json.RawMessage(`{"type":"string"}`)}
	_, err = mergeToolDescriptors(roles, map[string][]*mcp.Tool{"coordinator": {tool}, "worker": {different}})
	if err == nil || !strings.Contains(err.Error(), "different output schemas") {
		t.Fatalf("role-specific output mismatch accepted: %v", err)
	}
	_, err = mergeToolDescriptors(roles, map[string][]*mcp.Tool{"coordinator": {tool}, "worker": {{Name: "example", InputSchema: input}}})
	if err == nil || !strings.Contains(err.Error(), "different output schemas") {
		t.Fatalf("role-specific absent output schema accepted: %v", err)
	}
}
