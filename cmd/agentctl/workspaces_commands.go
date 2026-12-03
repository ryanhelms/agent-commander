package main

// The Workspaces system plugin's owner-local commands.
var workspaceCommand = command{
	name: "workspace",
	usage: `  agentctl workspace list                List local workspaces
  agentctl workspace root get WORKSPACE HOST
  agentctl workspace root set WORKSPACE HOST ROOT
  agentctl project root get PROJECT HOST
  agentctl project root set PROJECT HOST ROOT
                                         Read or set a host's working root`,
	call: func(args []string) (apiCall, error) {
		if len(args) == 2 && args[1] == "list" {
			return apiCall{method: "GET", path: "/v1/workspaces"}, nil
		}
		return workingRootCall("workspaces", args[1:])
	},
}
