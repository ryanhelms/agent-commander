package service

// agentsSurfacePoints are the conversation and wall points the Agents system
// plugin declares for the app (plugin platform, items 6.9 to 6.11), each with
// its contract schema. The service only checks and publishes the entries; the
// app's Agents half reads them from the registry's stream and draws them with
// its own components. No entry reaches an agent: a result renderer and a tool
// kind change how Pretty draws a call, and a composer entry's text is part of
// a message only when the person sends it.
var agentsSurfacePoints = []struct{ id, schema string }{
	{"transcript.result_renderers", "result-renderer"},
	{"transcript.tool_kinds", "tool-kind"},
	{"wall.tiles", "figure-entry"},
	{"wall.work_lists", "wall-work-list"},
	{"pip.rows", "figure-entry"},
	{"composer.attachments", "composer-attachment"},
	{"composer.commands", "composer-command"},
	{"context.actions", "context-action"},
}
