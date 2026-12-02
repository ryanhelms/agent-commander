package service

import (
	"encoding/json"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// agentsPluginID is the Agents system plugin, the same ID as its Swift half
// (AgentsSystemPlugin).
const agentsPluginID = "commander.agents"

// gitIntegration is the Agents plugin's own integrations.vcs entry: the Git
// that run worktrees, commits and integration use (internal/worktrees).
var gitIntegration = pluginapi.VCSIntegration{
	ID: agentsPluginID + ".git", Name: "Git", Website: "https://git-scm.com", Markers: []string{".git"},
}

// delegateOperation describes the existing worker delegation route. The
// caller binding and the route's authorization remain with the service.
var delegateOperation = json.RawMessage(`{
  "id": "commander.agents.delegate",
  "version": 1,
  "description": "Delegate an assignment to a worker in a run.",
  "input_schema": {
    "type": "object",
    "required": ["run_id", "name", "task"],
    "properties": {
      "run_id": {"type": "string"},
      "parent_id": {"type": "string"},
      "name": {"type": "string"},
      "task": {"type": "string"},
      "client": {"type": "string"},
      "host": {"type": "string"},
      "kind": {"type": "string", "enum": ["research", "review", "coding"]},
      "idempotency_key": {"type": "string"}
    }
  },
  "result_schema": {"type": "object", "required": ["id"], "properties": {"id": {"type": "string"}}},
  "error_schema": {"type": "object"},
  "authority": {"action": "agent.delegate"},
  "retry": "idempotency_key",
  "progress": "operation"
}`)

// registerAgentsPoints declares integrations.tasks and integrations.vcs and
// contributes Git to the second (plugin platform, item 6.14). The same call
// declares the plugin's conversation and wall points (agentsSurfacePoints,
// items 6.9 to 6.11), because one Declare holds all of an owner's points. Entries are
// listed: an issue tracker's agent reach is still its tools and their project
// grants, and runs use Git directly, so a third-party version control entry
// runs nothing.
func registerAgentsPoints(registry *contributions.Registry) error {
	declared := append([]struct{ id, schema string }{{plugins.TaskPoint, "task-integration"}, {plugins.VCSPoint, "vcs-integration"}},
		agentsSurfacePoints...)
	points := make([]contributions.Point, 0, len(declared))
	for _, p := range declared {
		schema, err := pluginapi.SchemaSource(p.schema)
		if err != nil {
			return err
		}
		points = append(points, contributions.Point{ID: p.id, Version: 1, Schema: schema})
	}
	owner := contributions.Owner{ID: agentsPluginID, Version: buildinfo.Current(), System: true}
	if _, err := registry.Declare(owner, points); err != nil {
		return err
	}
	git, err := json.Marshal(gitIntegration)
	if err != nil {
		return err
	}
	_, err = registry.Put(owner, map[string][]json.RawMessage{
		plugins.VCSPoint:       {git},
		plugins.OperationPoint: {delegateOperation},
	})
	return err
}
