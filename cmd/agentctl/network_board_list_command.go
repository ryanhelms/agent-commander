package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"

	"agentcommander/internal/localapi"
	"agentcommander/internal/mcpbridge"
	"agentcommander/internal/networkclient"
)

var networkBoardListCommand = command{
	name:  "network-board-list",
	usage: "  agentctl network-board-list [--workspace ID]  List shared workspaces or their cards",
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		flags := flag.NewFlagSet("network-board-list", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		workspace := flags.String("workspace", "", "list cards in this workspace")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("usage: agentctl network-board-list [--workspace ID]")
		}
		if os.Getenv("AGENT_COMMANDER_ROLE") != "coordinator" {
			return errors.New("network board listing needs a Commander-managed coordinator")
		}
		actor, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_WORKER_ID"))
		if err != nil {
			return errors.New("network board listing needs a Commander-managed worker identity")
		}
		run, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_RUN_ID"))
		token := os.Getenv("AGENT_COMMANDER_TOKEN")
		if err != nil || token == "" {
			return errors.New("missing Commander run identity or scoped credential")
		}
		socket, err := networkclient.Socket(os.Getenv("COMMANDER_NETWORK_SOCKET"))
		if err != nil {
			return err
		}
		data, err := mcpbridge.NetworkBoardList(ctx, socket, token, run, actor, *workspace)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(data)
		return err
	},
}
