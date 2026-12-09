package service

import (
	"encoding/json"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/plugins"
	"agentcommander/internal/workspaceoperations"
)

const workspacesPluginID = "commander.workspaces"

func registerWorkspaceOperations(registry *contributions.Registry) error {
	owner := contributions.Owner{ID: workspacesPluginID, Version: buildinfo.Current(), System: true}
	_, err := registry.Put(owner, map[string][]json.RawMessage{plugins.OperationPoint: workspaceoperations.RootDescriptors()})
	return err
}
