package mcpbridge

import (
	"context"
	"encoding/json"
	"time"

	"agentcommander/internal/frontendtools"
	"agentcommander/internal/localapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type frontendArguments struct {
	Name      string         `json:"name" jsonschema:"exact name returned by commander_frontend_tools"`
	Arguments map[string]any `json:"arguments" jsonschema:"arguments that match the selected tool's parameter schema"`
}

func registerFrontendTools(ctx context.Context, s *mcp.Server, c *localapi.Client, workerPath string) {
	path := workerPath + "/frontend-tools"
	register(s, "commander_frontend_tools", "List tools offered by the app for the current Commander follow-up, including argument schemas. Use this when the developer requests an app tool.", func(ctx context.Context, _ struct{}) (json.RawMessage, error) {
		return frontendtools.List(ctx, c, workerPath)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name: "commander_call_frontend", Description: "Invoke a tool offered for this follow-up and wait for the app's result. Use the exact name and validated arguments from commander_frontend_tools.",
	}, func(ctx context.Context, request *mcp.CallToolRequest, _ frontendArguments) (*mcp.CallToolResult, any, error) {
		// Keep the validated wire arguments. The typed MCP decoder uses float64
		// for numbers in arbitrary maps and can round an exact integer.
		result, err := frontendtools.Call(ctx, c, workerPath, request.Params.Arguments)
		if err != nil {
			return nil, nil, err
		}
		content := []mcp.Content{&mcp.TextContent{Text: result.Content}}
		if result.Error != "" {
			content = append(content, &mcp.TextContent{Text: result.Error})
		}
		return &mcp.CallToolResult{Content: content, IsError: result.Error != ""}, nil, nil
	})
	ready, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// Older services and coordinator sessions can use the other MCP tools.
	_, _ = c.Do(ready, "POST", path+"/ready", struct{}{})
}
