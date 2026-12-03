package service

import (
	"encoding/json"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/networkclient"
	"agentcommander/internal/plugins"
)

const networkPluginID = "commander.network"

// Network contributes descriptive operation metadata; the private system
// composition separately registers its compiled device-client binding.
func registerNetworkPoints(registry *contributions.Registry) error {
	owner := contributions.Owner{ID: networkPluginID, Version: buildinfo.Current(), System: true}
	if _, err := registry.Declare(owner, nil); err != nil {
		return err
	}
	_, err := registry.Put(owner, map[string][]json.RawMessage{plugins.OperationPoint: {networkclient.ThreadDescriptor()}})
	return err
}
