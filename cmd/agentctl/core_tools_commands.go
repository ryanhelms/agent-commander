package main

import (
	"context"

	"agentcommander/internal/mcpbridge"
)

// The core tools' agentctl subcommand: serve MCP for a managed actor. The
// composition root (system_plugins.go) lists it.

var mcpCommand = command{
	name:  "mcp",
	usage: "  agentctl mcp                           Serve MCP for a managed actor over stdio",
	run: func(ctx context.Context, env commandEnv, _ []string) error {
		return mcpbridge.Run(ctx, env.api)
	},
}
