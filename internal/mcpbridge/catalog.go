package mcpbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"

	"agentcommander/internal/localapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ToolDescriptor holds the schemas actually advertised by a managed MCP
// server and the roles for which those schemas are registered. OutputSchema
// is nil when the server does not advertise one.
type ToolDescriptor struct {
	Name         string          `json:"name"`
	InputSchema  json.RawMessage `json:"input_schema"`
	OutputSchema json.RawMessage `json:"output_schema,omitempty"`
	Roles        []string        `json:"roles"`
}

// ToolDescriptors discovers registered tools through the MCP protocol. It
// refuses to combine a tool whose roles advertise different schemas.
func ToolDescriptors(ctx context.Context) ([]ToolDescriptor, error) {
	catalogs := map[string][]*mcp.Tool{}
	roles := []string{"coordinator", "worker"}
	for _, role := range roles {
		tools, err := toolsForRole(ctx, role)
		if err != nil {
			return nil, err
		}
		catalogs[role] = tools
	}
	return mergeToolDescriptors(roles, catalogs)
}

func mergeToolDescriptors(roles []string, catalogs map[string][]*mcp.Tool) ([]ToolDescriptor, error) {
	var descriptors []ToolDescriptor
	byName := map[string]int{}
	for _, role := range roles {
		for _, tool := range catalogs[role] {
			schema, err := json.Marshal(tool.InputSchema)
			if err != nil {
				return nil, fmt.Errorf("marshal MCP tool %q input schema: %w", tool.Name, err)
			}
			var output []byte
			if tool.OutputSchema != nil {
				output, err = json.Marshal(tool.OutputSchema)
				if err != nil {
					return nil, fmt.Errorf("marshal MCP tool %q output schema: %w", tool.Name, err)
				}
			}
			if index, ok := byName[tool.Name]; ok {
				if !bytes.Equal(descriptors[index].InputSchema, schema) {
					return nil, fmt.Errorf("MCP tool %q advertises different input schemas by role", tool.Name)
				}
				if !bytes.Equal(descriptors[index].OutputSchema, output) {
					return nil, fmt.Errorf("MCP tool %q advertises different output schemas by role", tool.Name)
				}
				descriptors[index].Roles = append(descriptors[index].Roles, role)
				continue
			}
			byName[tool.Name] = len(descriptors)
			descriptors = append(descriptors, ToolDescriptor{Name: tool.Name, InputSchema: schema, OutputSchema: output, Roles: []string{role}})
		}
	}
	return descriptors, nil
}

// ToolNames lists the tools Commander registers for a managed session in role,
// so the harness permission policy can be checked against them.
func ToolNames(ctx context.Context, role string) ([]string, error) {
	tools, err := toolsForRole(ctx, role)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names, nil
}

func toolsForRole(ctx context.Context, role string) ([]*mcp.Tool, error) {
	// Listing calls no service, so the identity and sockets are placeholders.
	server, err := buildServer(ctx, localapi.New(os.DevNull, "catalog"), map[string]string{
		"AGENT_COMMANDER_WORKER_ID": "catalog", "AGENT_COMMANDER_RUN_ID": "catalog",
		"AGENT_COMMANDER_TOKEN": "catalog", "AGENT_COMMANDER_ROLE": role,
		"COMMANDER_NETWORK_SOCKET": os.DevNull,
	}, nil)
	if err != nil {
		return nil, err
	}
	serverSide, clientSide := mcp.NewInMemoryTransports()
	session, err := server.Connect(ctx, serverSide, nil)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "catalog", Version: "0.1.0"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	var tools []*mcp.Tool
	for tool, err := range client.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		tools = append(tools, tool)
	}
	return tools, nil
}
