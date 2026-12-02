package main

import (
	"errors"
	"os"

	"agentcommander/internal/localapi"
)

// The worker ID selects the route. The service authenticates the worker and
// checks that the request belongs to it before changing the question.
var withdrawQuestionCommand = command{
	name:  "withdraw-question",
	usage: "  agentctl withdraw-question REQUEST     Withdraw your pending ordinary question",
	call: func(args []string) (apiCall, error) {
		if len(args) != 2 {
			return apiCall{}, errInvalidArgs
		}
		worker, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_WORKER_ID"))
		if err != nil {
			return apiCall{}, errors.New("withdraw-question needs a Commander-managed worker identity")
		}
		request, err := localapi.Segment(args[1])
		if err != nil {
			return apiCall{}, err
		}
		return apiCall{method: "POST", path: "/v1/workers/" + worker + "/questions/" + request + "/withdraw"}, nil
	},
}
