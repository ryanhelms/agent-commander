package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"

	"agentcommander/internal/agents"
	"agentcommander/internal/localapi"
)

func statusOptions(args []string) (agents.StatusInput, error) {
	var input agents.StatusInput
	var secondsSet, workersSet bool
	for len(args) > 0 {
		switch args[0] {
		case "--wait-seconds":
			if secondsSet || len(args) < 2 {
				return input, errInvalidArgs
			}
			n, err := strconv.Atoi(args[1])
			if err != nil {
				return input, errInvalidArgs
			}
			input.Seconds, secondsSet, args = n, true, args[2:]
		case "--wait-for-workers":
			if workersSet {
				return input, errInvalidArgs
			}
			input.WaitForWorkers, workersSet, args = true, true, args[1:]
		default:
			return input, errInvalidArgs
		}
	}
	return input, nil
}

var statusCommand = command{
	name: "status",
	usage: `  agentctl status [--wait-seconds N] [--wait-for-workers]
                                         Read managed run status`,
	run: func(ctx context.Context, env commandEnv, args []string) error {
		input, err := statusOptions(args[1:])
		if err != nil {
			return errors.New("usage: agentctl status [--wait-seconds N] [--wait-for-workers]")
		}
		actor, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_WORKER_ID"))
		if err != nil {
			return errors.New("status needs a Commander-managed worker identity")
		}
		runID, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_RUN_ID"))
		if err != nil || os.Getenv("AGENT_COMMANDER_TOKEN") == "" {
			return errors.New("missing Commander run identity or scoped credential")
		}
		data, err := agents.RunStatus(ctx, env.api, "/v1/runs/"+runID, actor, input)
		if err != nil {
			return err
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, data, "", "  "); err != nil {
			return err
		}
		pretty.WriteByte('\n')
		_, err = pretty.WriteTo(os.Stdout)
		return err
	},
}
