package service

import (
	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// registerRepositoryPoints declares the discovery contract for source
// control providers. Invocations and authorization need separate contracts.
func registerRepositoryPoints(registry *contributions.Registry) error {
	schema, err := pluginapi.SchemaSource("repository-provider")
	if err != nil {
		return err
	}
	owner := contributions.Owner{ID: "commander.repositories", Version: buildinfo.Current(), System: true}
	_, err = registry.Declare(owner, []contributions.Point{{ID: plugins.RepositoryProviderPoint, Version: 1, Schema: schema}})
	return err
}
