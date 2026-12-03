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

// DelegateInput is the managed delegation tool's public input. The managed
// connection supplies the run and parent separately from these arguments.
type DelegateInput struct {
	Name   string `json:"name"`
	Task   string `json:"task"`
	Client string `json:"client,omitempty" jsonschema:"choose an available client for this worker; omit to inherit the run's client"`
	Host   string `json:"host,omitempty" jsonschema:"configured SSH host alias; omit for this Mac"`
	Kind   string `json:"kind,omitempty" jsonschema:"research, review, or coding; coding uses an isolated Git worktree"`
	Key    string `json:"idempotency_key,omitempty" jsonschema:"reuse this key when retrying the same delegation"`
}

// DelegateCLIRequest preserves the CLI's historical omission of empty options.
// The supplied parent is still checked by the service against the caller.
func DelegateCLIRequest(parent string, in DelegateInput) map[string]string {
	return delegateRequest(parent, in, false)
}

func delegateRequest(parent string, in DelegateInput, includeEmpty bool) map[string]string {
	request := map[string]string{"parent_id": parent, "name": in.Name, "task": in.Task}
	for key, value := range map[string]string{"client": in.Client, "host": in.Host, "kind": in.Kind, "idempotency_key": in.Key} {
		if includeEmpty || value != "" {
			request[key] = value
		}
	}
	return request
}

// Delegate sends the managed connection's already-validated run path and
// bound parent to the existing route using its client credential. Neither
// this adapter nor its operation ID authenticates the caller: the route and
// handler enforce authorization, admission and idempotency.
func Delegate(ctx context.Context, client *localapi.Client, runPath, parent string, in DelegateInput) (json.RawMessage, error) {
	return client.Do(ctx, "POST", runPath+"/workers", delegateRequest(parent, in, true))
}
