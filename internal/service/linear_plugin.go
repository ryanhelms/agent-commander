package service

import (
	"encoding/json"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/linear"
	"agentcommander/internal/plugins"
)

// registerLinearPlugin contributes Linear as an integrations.tasks entry
// (plugin platform, item 6.14). The entry names the compiled linear.issue.read
// tool. The tool still binds from agentctl's composition root, with its
// project grants and key files unchanged; reading the binding from the
// registry is item 5.14.
func registerLinearPlugin(registry *contributions.Registry) error {
	entry, err := json.Marshal(linear.TaskIntegration())
	if err != nil {
		return err
	}
	owner := contributions.Owner{ID: linear.PluginID, Version: buildinfo.Current(), System: true}
	_, err = registry.Put(owner, map[string][]json.RawMessage{plugins.TaskPoint: {entry}})
	return err
}
