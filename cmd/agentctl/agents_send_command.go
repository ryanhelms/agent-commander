package main

import (
	"strings"

	"agentcommander/internal/localapi"
)

// sendCommand is the managed-worker counterpart to commander_send. The
// service, not the target ID, decides whether the caller controls the worker.
var sendCommand = command{
	name: "send",
	usage: `  agentctl send [--idempotency-key KEY] WORKER TEXT
                                         Send a managed worker a follow-up`,
	call: sendCall,
}

func sendCall(args []string) (apiCall, error) {
	args = args[1:]
	key := ""
	if len(args) > 0 && args[0] == "--idempotency-key" {
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return apiCall{}, errInvalidArgs
		}
		key, args = args[1], args[2:]
	}
	if len(args) < 2 || strings.HasPrefix(args[0], "--") {
		return apiCall{}, errInvalidArgs
	}
	id, err := localapi.Segment(args[0])
	if err != nil {
		return apiCall{}, err
	}
	return apiCall{method: "POST", path: "/v1/workers/" + id + "/messages", input: map[string]string{
		"text": strings.Join(args[1:], " "), "idempotency_key": key,
	}}, nil
}
