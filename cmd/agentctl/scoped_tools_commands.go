package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	"agentcommander/internal/localapi"
)

// listToolsCommand uses the same worker-authorized route as the managed MCP
// tool. Listing is discovery, not a grant to invoke an extension.
var listToolsCommand = command{
	name:  "list-tools",
	usage: "  agentctl list-tools                    List this coordinator's scoped tools",
	run: func(ctx context.Context, env commandEnv, args []string) error {
		if len(args) != 1 {
			return errors.New("usage: agentctl list-tools")
		}
		return listTools(ctx, env.api, os.Getenv("AGENT_COMMANDER_RUN_ID"), os.Getenv("AGENT_COMMANDER_WORKER_ID"), os.Stdout)
	},
}

func listTools(ctx context.Context, client *localapi.Client, runID, workerID string, out io.Writer) error {
	run, err := localapi.Segment(runID)
	if err != nil {
		return errors.New("list-tools needs a Commander-managed run identity")
	}
	worker, err := localapi.Segment(workerID)
	if err != nil {
		return errors.New("list-tools needs a Commander-managed worker identity")
	}
	data, err := client.Do(ctx, http.MethodGet, "/v1/runs/"+run+"/workers/"+worker+"/tools", nil)
	if err != nil {
		return err
	}
	// Do not decode into interface{}: descriptors can contain integer schema
	// values that float64 cannot represent. Indent preserves the raw numbers.
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, data, "", "  "); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, pretty.String())
	return err
}
