package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"agentcommander/internal/localapi"
	"agentcommander/internal/mcpbridge"
	"agentcommander/internal/networkclient"
)

var networkThreadCommand = command{
	name:  "network-thread",
	usage: "  agentctl network-thread [--text TEXT] REQUEST  Read or comment on a network thread",
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		flags := flag.NewFlagSet("network-thread", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		comment := flags.String("text", "", "comment text")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return errors.New("usage: agentctl network-thread [--text TEXT] REQUEST")
		}
		var text *string
		flags.Visit(func(f *flag.Flag) {
			if f.Name == "text" {
				text = comment
			}
		})
		if os.Getenv("AGENT_COMMANDER_ROLE") != "coordinator" {
			return errors.New("network thread needs a Commander-managed coordinator")
		}
		actor, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_WORKER_ID"))
		if err != nil {
			return errors.New("network thread needs a Commander-managed worker identity")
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
		data, err := mcpbridge.NetworkThread(ctx, socket, token, run, actor, flags.Arg(0), text)
		if err != nil {
			if text != nil && *text != "" {
				return fmt.Errorf("network thread comment may have been posted; read the thread before retrying: %w", err)
			}
			return err
		}
		// A broken output pipe must report that a comment may already exist.
		pipe := make(chan os.Signal, 1)
		signal.Notify(pipe, syscall.SIGPIPE)
		defer signal.Stop(pipe)
		_, err = os.Stdout.Write(data)
		if err != nil && text != nil && *text != "" {
			return fmt.Errorf("network thread comment may have been posted; read the thread before retrying: %w", err)
		}
		return err
	},
}
