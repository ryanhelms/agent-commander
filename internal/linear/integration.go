package linear

import pluginapi "agentcommander/plugin-api"

// PluginID is the Linear system plugin.
const PluginID = "commander.linear"

// TaskIntegration is Linear's integrations.tasks entry. It names the
// compiled issue lookup and nothing else: the tool, its grant settings
// (credential and team_ids) and the key files under linear-credentials/ are
// unchanged, and the entry carries no credential.
func TaskIntegration() pluginapi.TaskIntegration {
	return pluginapi.TaskIntegration{
		ID: PluginID, Name: "Linear", Website: "https://linear.app",
		Description: "Read one issue by its identifier from a project's allowed teams.",
		Tools:       pluginapi.TaskIntegrationTools{ReadIssue: IssueReadID},
	}
}
