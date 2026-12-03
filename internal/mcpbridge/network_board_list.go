package mcpbridge

import (
	"context"
	"encoding/json"
)

// NetworkBoardList uses the managed MCP board transport in list mode only.
// The device and relay continue to enforce coordinator and workspace access.
func NetworkBoardList(ctx context.Context, socket, token, run, actor, workspace string) (json.RawMessage, error) {
	body, err := json.Marshal(struct {
		Op        string `json:"op"`
		Workspace string `json:"workspace,omitempty"`
	}{"list", workspace})
	if err != nil {
		return nil, err
	}
	client := newDeviceCoordinator(socket, token, run, actor)
	defer client.client.CloseIdleConnections()
	return client.post(ctx, "board", body)
}
