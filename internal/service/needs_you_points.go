package service

import (
	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	pluginapi "agentcommander/plugin-api"
)

const needsYouRequestKindPoint = "needs_you.request_kinds"

// registerNeedsYouPoints declares the display contract for write tool approvals.
// Needs You's native ID has a hyphen. The service registry uses dotted manifest
// IDs, so its declaration uses commander.needs_you.
func registerNeedsYouPoints(registry *contributions.Registry) error {
	schema, err := pluginapi.SchemaSource("request-kind")
	if err != nil {
		return err
	}
	owner := contributions.Owner{ID: "commander.needs_you", Version: buildinfo.Current(), System: true}
	_, err = registry.Declare(owner, []contributions.Point{{ID: needsYouRequestKindPoint, Version: 1, Schema: schema}})
	return err
}
