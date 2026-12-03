package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"agentcommander/internal/localapi"
)

// command is one agentctl subcommand. System plugins contribute them; the
// composition root (system_plugins.go) lists them in usage order, and run and
// the usage text read that list.
type command struct {
	name string
	// usage is the command's lines in the usage text. It is empty for a
	// command that agentctl or the service starts for itself.
	usage string
	// run carries out a command that is not one API call. It receives every
	// argument, the command's name first.
	run func(ctx context.Context, env commandEnv, args []string) error
	// call maps a command to one API call, whose result run prints as
	// indented JSON. It receives every argument, the command's name first.
	call func(args []string) (apiCall, error)
	// options describes the flags registered by this command's actual parser.
	// A nil function means option discovery has not been implemented.
	options func() ([]commandOption, error)
}

type commandOption struct {
	Field   string `json:"field"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Default string `json:"default"`
}

// commandEnv is what every command may use.
type commandEnv struct {
	paths localapi.Paths
	api   *localapi.Client
}

// apiCall is one request to the local API service.
type apiCall struct {
	method, path string
	input        any
	once         bool
	// ownerOnly denies a token-bearing invocation before any dispatch.
	ownerOnly bool
	// validateResponse checks a successful response before it is reported.
	validateResponse func(json.RawMessage) error
	// refusal is the feature-owned fixed response recognized for a one-shot call.
	refusal *localapi.FixedRefusal
	// open, when set, runs after the result prints. Its error is reported
	// and does not fail the command, because the service saved the result.
	open func(ctx context.Context, result []byte) error
}

// errInvalidArgs from a call makes run report the command's arguments as
// invalid, followed by the usage text.
var errInvalidArgs = errors.New("invalid arguments")

const (
	usageHeader = "Agent Commander\n"
	usageFooter = `Arguments containing whitespace should be quoted by the calling shell.
Set AGENT_COMMANDER_HOME for an isolated service or AGENT_COMMANDER_SOCKET for its socket.`
)

// usageText is built from the listed commands, in their order.
func usageText() string {
	var b strings.Builder
	b.WriteString(usageHeader)
	b.WriteString("\n")
	for _, c := range systemCommands() {
		if c.usage != "" {
			b.WriteString(c.usage)
			b.WriteString("\n")
		}
	}
	b.WriteString("\n")
	b.WriteString(usageFooter)
	return b.String()
}

func findCommand(name string) (command, bool) {
	for _, c := range systemCommands() {
		if c.name == name {
			return c, true
		}
	}
	return command{}, false
}

// The kernel's own commands: the service, the plugin host and the raw API.

var startCommand = command{
	name:  "start",
	usage: "  agentctl start                         Start the local API service",
	run: func(ctx context.Context, env commandEnv, _ []string) error {
		return start(ctx, env.paths)
	},
}

var serveCommand = command{
	name: "serve",
	run: func(ctx context.Context, env commandEnv, _ []string) error {
		return serve(ctx, env.paths)
	},
}

var pluginsCommand = command{
	name: "plugin",
	usage: `  agentctl plugin install|list|grant|revoke|remove ...
                                         Manage user plugins (see agentctl plugin)`,
	run: func(ctx context.Context, env commandEnv, args []string) error {
		return pluginCommand(ctx, env.paths.State, args[1:])
	},
}

var apiCommand = command{
	name:  "api",
	usage: "  agentctl api METHOD /v1/PATH           Call the API with an optional JSON body on stdin",
	call: func(args []string) (apiCall, error) {
		if len(args) != 3 {
			return apiCall{}, errInvalidArgs
		}
		method := strings.ToUpper(args[1])
		switch method {
		case "GET", "HEAD":
			return apiCall{method: method, path: args[2]}, nil
		case "POST", "PUT", "PATCH", "DELETE":
		default:
			return apiCall{}, errInvalidArgs
		}
		info, err := os.Stdin.Stat()
		if err != nil {
			return apiCall{}, err
		}
		var input any
		if info.Mode()&os.ModeCharDevice == 0 {
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				return apiCall{}, err
			}
			if len(b) > 0 {
				if !json.Valid(b) {
					return apiCall{}, errors.New("stdin must contain JSON")
				}
				input = json.RawMessage(b)
			}
		}
		return apiCall{method: method, path: args[2], input: input}, nil
	},
}
