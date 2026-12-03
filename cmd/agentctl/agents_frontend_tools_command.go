package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"agentcommander/internal/frontendtools"
	"agentcommander/internal/localapi"
)

// Frontend tool discovery remains scoped to the authenticated worker and its
// active follow-up. Listing does not announce a frontend tool bridge.
var frontendToolsCommand = command{
	name:  "frontend-tools",
	usage: "  agentctl frontend-tools                List frontend tools for this managed follow-up",
	run: func(ctx context.Context, env commandEnv, args []string) error {
		if len(args) != 1 {
			return errors.New("usage: agentctl frontend-tools")
		}
		worker, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_WORKER_ID"))
		if err != nil || os.Getenv("AGENT_COMMANDER_TOKEN") == "" {
			return errors.New("frontend-tools needs a Commander-managed worker identity and credential")
		}
		result, err := frontendtools.List(ctx, env.api, "/v1/workers/"+worker)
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
