package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"

	"agentcommander/internal/localapi"
	"agentcommander/internal/needsyou"
)

var waitCommand = command{
	name: "wait",
	usage: `  agentctl wait [--timeout-seconds N] [--] REQUEST
                                         Wait for a managed worker's question`,
	run: func(ctx context.Context, env commandEnv, args []string) error {
		request, seconds, err := waitArguments(args)
		if err == errInvalidArgs {
			return errors.New("usage: agentctl wait [--timeout-seconds N] [--] REQUEST")
		}
		if err != nil {
			return err
		}
		worker, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_WORKER_ID"))
		if err != nil || os.Getenv("AGENT_COMMANDER_TOKEN") == "" {
			return errors.New("wait needs a Commander-managed worker identity and credential")
		}
		result, err := needsyou.WaitQuestion(ctx, env.api, "/v1/workers/"+worker, request, seconds, os.Getenv("AGENT_COMMANDER_PERSISTENT_SSH_WAIT") == "1")
		if err != nil {
			return err
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, result, "", "  "); err != nil {
			return err
		}
		pretty.WriteByte('\n')
		_, err = pretty.WriteTo(os.Stdout)
		return err
	},
}

func waitArguments(args []string) (string, int, error) {
	args = args[1:]
	seconds := 0
	if len(args) > 0 && args[0] == "--timeout-seconds" {
		if len(args) < 2 {
			return "", 0, errInvalidArgs
		}
		var err error
		seconds, err = strconv.Atoi(args[1])
		if err != nil {
			return "", 0, errInvalidArgs
		}
		args = args[2:]
	}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) != 1 {
		return "", 0, errInvalidArgs
	}
	if _, err := localapi.Segment(args[0]); err != nil {
		return "", 0, err
	}
	return args[0], seconds, nil
}
