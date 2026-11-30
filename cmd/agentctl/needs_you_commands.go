package main

import "strings"

// The Needs you system plugin's agentctl subcommand: answer a pending
// question. It moved out of main.go unchanged; the composition root
// (system_plugins.go) lists it.

var replyCommand = command{
	name:  "reply",
	usage: "  agentctl reply REQUEST ANSWER          Answer a pending question",
	call: func(args []string) (apiCall, error) {
		id, err := runID(args)
		if err != nil {
			return apiCall{}, err
		}
		if len(args) < 3 {
			return apiCall{}, errInvalidArgs
		}
		return apiCall{method: "POST", path: "/v1/requests/" + id + "/reply", input: map[string]string{"answer": strings.Join(args[2:], " ")}}, nil
	},
}
