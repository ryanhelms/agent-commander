package main

import (
	"context"
	"errors"
	"os"

	"agentcommander/internal/localapi"
	"agentcommander/internal/networkclient"
)

var networkReceiptCommand = command{
	name:  "network-receipt",
	usage: "  agentctl network-receipt ID           Retrieve a coordinator operation receipt",
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		if len(args) != 2 {
			return errors.New("usage: agentctl network-receipt ID")
		}
		if os.Getenv("AGENT_COMMANDER_ROLE") != "coordinator" {
			return errors.New("network receipt needs a Commander-managed coordinator")
		}
		actor, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_WORKER_ID"))
		if err != nil {
			return errors.New("network receipt needs a Commander-managed worker identity")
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
		data, err := localapi.New(socket, token).Coordinator(ctx, "receipt", runID, actor, struct {
			ID string `json:"id"`
		}{ID: args[1]})
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(data)
		return err
	},
}
