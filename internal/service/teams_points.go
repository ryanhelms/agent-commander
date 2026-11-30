package service

import (
	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// teamsPluginID is the Teams system plugin, the same ID as its Swift half
// (TeamsSystemPlugin).
const teamsPluginID = "commander.teams"

// registerTeamsPoints declares agent.packs (plugin platform, item 6.14). A
// pack is listed only: no run or prompt receives its files, because anything
// an agent can reach needs a per-project grant and packs have none yet.
func registerTeamsPoints(registry *contributions.Registry) error {
	schema, err := pluginapi.SchemaSource("agent-pack")
	if err != nil {
		return err
	}
	owner := contributions.Owner{ID: teamsPluginID, Version: buildinfo.Current(), System: true}
	_, err = registry.Declare(owner, []contributions.Point{{ID: plugins.PackPoint, Version: 1, Schema: schema}})
	return err
}
