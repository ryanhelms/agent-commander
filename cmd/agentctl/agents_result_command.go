package main

import (
	"errors"
	"os"
	"strings"

	"agentcommander/internal/localapi"
)

type resultTest struct {
	Command string `json:"command"`
	Outcome string `json:"outcome"`
}

type resultInput struct {
	Result   string       `json:"result"`
	Revision string       `json:"revision,omitempty"`
	Tests    []resultTest `json:"tests,omitempty"`
}

// resultCommand selects the managed worker; the service authorizes the token
// and decides whether the revision belongs to that worker's coding assignment.
var resultCommand = command{
	name: "result",
	usage: `  agentctl result [--revision REV] [--test COMMAND OUTCOME]... [--] RESULT
                                         Report managed findings and test evidence`,
	call: func(args []string) (apiCall, error) {
		args = args[1:]
		var input resultInput
		revisionSet := false
		for len(args) > 0 {
			switch args[0] {
			case "--revision":
				if revisionSet || len(args) < 2 {
					return apiCall{}, errInvalidArgs
				}
				revisionSet = true
				input.Revision, args = args[1], args[2:]
			case "--test":
				if len(args) < 3 {
					return apiCall{}, errInvalidArgs
				}
				input.Tests = append(input.Tests, resultTest{Command: args[1], Outcome: args[2]})
				args = args[3:]
			case "--":
				args = args[1:]
				goto findings
			default:
				if strings.HasPrefix(args[0], "--") {
					return apiCall{}, errInvalidArgs
				}
				goto findings
			}
		}
	findings:
		if len(args) == 0 {
			return apiCall{}, errInvalidArgs
		}
		worker, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_WORKER_ID"))
		if err != nil {
			return apiCall{}, errors.New("result needs a Commander-managed worker identity")
		}
		input.Result = strings.Join(args, " ")
		return apiCall{method: "POST", path: "/v1/workers/" + worker + "/result", input: input}, nil
	},
}
