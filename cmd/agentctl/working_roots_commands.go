package main

import "agentcommander/internal/localapi"

// workingRootCall adapts workspace and project root commands to their owner routes.
func workingRootCall(resource string, args []string) (apiCall, error) {
	if len(args) < 4 || args[0] != "root" ||
		(args[1] != "get" && args[1] != "set") ||
		(args[1] == "get" && len(args) != 4) || (args[1] == "set" && len(args) != 5) {
		return apiCall{}, errInvalidArgs
	}
	id, err := localapi.Segment(args[2])
	if err != nil {
		return apiCall{}, err
	}
	host, err := localapi.Segment(args[3])
	if err != nil {
		return apiCall{}, err
	}
	path := "/v1/" + resource + "/" + id + "/roots/" + host
	if args[1] == "get" {
		return apiCall{method: "GET", path: path}, nil
	}
	return apiCall{method: "POST", path: path, input: map[string]string{"root": args[4]}}, nil
}
