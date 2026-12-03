// Package agentsoperations adapts Agents operations to their existing API.
package agentsoperations

import (
	"context"
	"encoding/json"

	"agentcommander/internal/localapi"
)

const (
	DelegateID      = "commander.agents.delegate"
	DelegateVersion = 1
	DelegateRoute   = "POST /v1/runs/{run}/workers"
)

// DelegateCLIRequest preserves the CLI's historical omission of empty options.
// The supplied parent is still checked by the service against the caller.
func DelegateCLIRequest(parent string, in DelegateInput) map[string]string {
	return delegateRequest(parent, in, false)
}

// Delegate sends the managed connection's already-validated run path and
// bound parent to the existing route using its client credential. Neither
// this adapter nor its operation ID authenticates the caller: the route and
// handler enforce authorization, admission and idempotency.
func Delegate(ctx context.Context, client *localapi.Client, runPath, parent string, in DelegateInput) (json.RawMessage, error) {
	return client.Do(ctx, "POST", runPath+"/workers", delegateRequest(parent, in, true))
}
