package service

import (
	"encoding/json"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/toolregistry"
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

// ToolApprovalPresentation is the display metadata contributed by the exact
// bound write tool's plugin. Replies still use the request's choice IDs.
type ToolApprovalPresentation struct {
	Urgency string             `json:"urgency,omitempty"`
	Verbs   *ToolApprovalVerbs `json:"verbs,omitempty"`
}

type ToolApprovalVerbs struct {
	Allow string `json:"allow,omitempty"`
	Deny  string `json:"deny,omitempty"`
}

func toolApprovalPresentation(generation *toolGeneration, tool toolregistry.Descriptor) *ToolApprovalPresentation {
	if generation == nil || tool.Action != toolregistry.Write {
		return nil
	}
	entries := generation.plugins.WriteToolEntries(tool.ID, tool.Version, needsYouRequestKindPoint)
	if len(entries) == 0 {
		return nil
	}
	schema, err := pluginapi.Schema("request-kind")
	if err != nil {
		return nil
	}
	var presentation *ToolApprovalPresentation
	for _, entry := range entries {
		var document map[string]any
		if json.Unmarshal(entry, &document) != nil || document["tool"] != tool.ID || schema.Validate(document) != nil {
			continue
		}
		if presentation != nil {
			return nil // More than one valid entry for this tool.
		}
		var candidate ToolApprovalPresentation
		if err := json.Unmarshal(entry, &candidate); err != nil {
			continue
		}
		presentation = &candidate
	}
	if presentation == nil {
		return nil
	}
	if presentation.Verbs != nil && *presentation.Verbs == (ToolApprovalVerbs{}) {
		presentation.Verbs = nil
	}
	if presentation.Urgency == "" && presentation.Verbs == nil {
		return nil
	}
	return presentation
}
