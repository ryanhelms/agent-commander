package main

import (
	"errors"
	"os"
	"strings"

	"agentcommander/internal/localapi"
)

// askCommand selects the managed worker route. The service authenticates the
// worker before it records the question or resolves an idempotent retry.
var askCommand = command{
	name: "ask",
	usage: `  agentctl ask [--idempotency-key KEY] [--] QUESTION
                                         Ask a question as a managed worker`,
	call: func(args []string) (apiCall, error) {
		args = args[1:]
		key := ""
		if len(args) > 0 && args[0] == "--idempotency-key" {
			if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
				return apiCall{}, errInvalidArgs
			}
			key, args = args[1], args[2:]
		}
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		} else if len(args) > 0 && strings.HasPrefix(args[0], "--") {
			return apiCall{}, errInvalidArgs
		}
		if len(args) == 0 {
			return apiCall{}, errInvalidArgs
		}
		worker, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_WORKER_ID"))
		if err != nil {
			return apiCall{}, errors.New("ask needs a Commander-managed worker identity")
		}
		return apiCall{method: "POST", path: "/v1/workers/" + worker + "/questions", input: map[string]string{
			"question": strings.Join(args, " "), "idempotency_key": key,
		}}, nil
	},
}
