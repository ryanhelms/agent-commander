package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"

	"agentcommander/internal/localapi"
	"agentcommander/internal/networkclient"
)

// networkInboxQuery matches the managed MCP inbox input, including omitted
// zero values. The device validates cursor and wait bounds.
type networkInboxQuery struct {
	AfterMessageID string `json:"afterMessageId,omitempty"`
	WaitSeconds    int    `json:"waitSeconds,omitempty"`
}

var networkInboxCommand = command{
	name:  "network-inbox",
	usage: "  agentctl network-inbox [--after-message-id ID] [--wait-seconds N]  Read coordinator messages",
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		var query networkInboxQuery
		flags := flag.NewFlagSet("network-inbox", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		flags.StringVar(&query.AfterMessageID, "after-message-id", "", "last inbox message ID")
		flags.IntVar(&query.WaitSeconds, "wait-seconds", 0, "bounded wait in seconds")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("usage: agentctl network-inbox [--after-message-id ID] [--wait-seconds N]")
		}
		if os.Getenv("AGENT_COMMANDER_ROLE") != "coordinator" {
			return errors.New("network inbox needs a Commander-managed coordinator")
		}
		actor, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_WORKER_ID"))
		if err != nil {
			return errors.New("network inbox needs a Commander-managed worker identity")
		}
		runID, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_RUN_ID"))
		token := os.Getenv("AGENT_COMMANDER_TOKEN")
		if err != nil || token == "" {
			return errors.New("missing Commander run identity or scoped credential")
		}
		socket, err := networkclient.Socket(os.Getenv("COMMANDER_NETWORK_SOCKET"))
		if err != nil {
			return err
		}
		data, err := localapi.New(socket, token).Coordinator(ctx, "inbox", runID, actor, query)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(data)
		return err
	},
}
