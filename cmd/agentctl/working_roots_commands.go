package main

import "agentcommander/internal/workspaceoperations"

// workingRootCall adapts workspace and project root commands to their owner routes.
func workingRootCall(resource string, args []string) (apiCall, error) {
	if len(args) < 4 || args[0] != "root" ||
		(args[1] != "get" && args[1] != "set") ||
		(args[1] == "get" && len(args) != 4) || (args[1] == "set" && len(args) != 5) {
		return apiCall{}, errInvalidArgs
	}
	var root *string
	if args[1] == "set" {
		root = &args[4]
	}
	method, path, input, err := workspaceoperations.RootRequest(workspaceoperations.RootResource(resource), args[2], args[3], root)
	if err != nil {
		return apiCall{}, err
	}
	return apiCall{method: method, path: path, input: input}, nil
}
