package mcpbridge

import (
	"context"
	"encoding/json"
)

// NetworkThread uses the managed MCP thread transport. A nil text is omitted;
// a non-nil empty text is forwarded explicitly, as in the MCP tool.
func NetworkThread(ctx context.Context, socket, token, run, actor, request string, text *string) (json.RawMessage, error) {
	input, err := json.Marshal(struct {
		Request string  `json:"request"`
		Text    *string `json:"text,omitempty"`
	}{request, text})
	if err != nil {
		return nil, err
	}
	client := newDeviceCoordinator(socket, token, run, actor)
	defer client.client.CloseIdleConnections()
	return client.post(ctx, "thread", input)
}
