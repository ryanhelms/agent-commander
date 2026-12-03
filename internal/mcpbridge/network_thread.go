package mcpbridge

import (
	"context"
	"encoding/json"

	"agentcommander/internal/networkclient"
)

// NetworkThread uses the managed MCP thread transport. A nil text is omitted;
// a non-nil empty text is forwarded explicitly, as in the MCP tool.
func NetworkThread(ctx context.Context, socket, token, run, actor, request string, text *string) (json.RawMessage, error) {
	input, err := (networkclient.ThreadInput{Request: request, Text: text}).JSON()
	if err != nil {
		return nil, err
	}
	client := newDeviceCoordinator(socket, token, run, actor)
	defer client.client.CloseIdleConnections()
	return networkclient.ThreadBinding().Invoke(ctx, client, input)
}
