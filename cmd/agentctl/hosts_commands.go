package main

import (
	"context"
	"errors"
)

// The Hosts system plugin's agentctl subcommands: the headless service and
// the relay. They moved out of main.go unchanged; the composition root
// (system_plugins.go) lists them.

var hostsCommand = command{
	name:  "host",
	usage: "  agentctl host ...                      Install, check and deploy the headless service (see agentctl host)",
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		return hostCommand(ctx, args[1:])
	},
}

var relayCommand = command{
	name: "relay",
	usage: `  agentctl relay CONFIG.json             Serve the authenticated Commander relay
  agentctl relay --check CONFIG.json     Validate relay configuration without starting it`,
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		if len(args) == 3 && args[1] == "--check" {
			_, err := prepareRelay(args[2])
			return err
		}
		if len(args) != 2 {
			return errors.New("usage: agentctl relay [--check] CONFIG.json")
		}
		return serveRelay(ctx, args[1])
	},
}
