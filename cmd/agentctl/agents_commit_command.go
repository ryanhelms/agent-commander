package main

import (
	"errors"
	"os"
	"strings"

	"agentcommander/internal/localapi"
)

type commitInput struct {
	Files   []string `json:"files"`
	Message string   `json:"message"`
}

// commitCommand forwards to the managed worker's existing coding route. The
// service, not the CLI, authorizes the caller and executes the commit.
var commitCommand = command{
	name: "commit",
	usage: `  agentctl commit --message MESSAGE [--] [PATH...]
                                         Commit selected paths in the assigned coding worktree`,
	call: func(args []string) (apiCall, error) {
		if len(args) < 3 || args[1] != "--message" {
			return apiCall{}, errInvalidArgs
		}
		files := args[3:]
		if len(files) > 0 && files[0] == "--" {
			files = files[1:]
		} else if len(files) > 0 && strings.HasPrefix(files[0], "--") {
			return apiCall{}, errInvalidArgs
		}
		worker, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_WORKER_ID"))
		if err != nil {
			return apiCall{}, errors.New("commit needs a Commander-managed worker identity")
		}
		input := commitInput{Files: append([]string{}, files...), Message: args[2]}
		return apiCall{method: "POST", path: "/v1/workers/" + worker + "/coding/commit", input: input}, nil
	},
}
