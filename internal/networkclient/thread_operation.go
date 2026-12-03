package networkclient

import (
	"encoding/json"
	"errors"
	"flag"
	"io"

	"agentcommander/internal/operationtransport"
)

const (
	ThreadOperationID      = "commander.network.thread"
	ThreadOperationVersion = 1
	ThreadMCPName          = "commander_network_thread"
	ThreadCLIName          = "network-thread"
)

// ThreadDescriptor is descriptive metadata, not a policy decision. A single
// action covers both reads and comments, so it cannot establish write authority.
func ThreadDescriptor() json.RawMessage {
	return json.RawMessage(`{"id":"commander.network.thread","version":1,"description":"Read or comment on a network thread through the managed coordinator.","input_schema":{"type":"object","properties":{"request":{"type":"string"},"text":{"type":"string"}},"required":["request"],"additionalProperties":false},"result_schema":{"type":"object"},"error_schema":{"type":"object"},"authority":{"action":"network.thread"},"retry":"none","progress":"none"}`)
}

// ThreadBinding returns the same immutable device-client binding used by both
// adapters. It does not prove remote availability or grant access.
func ThreadBinding() operationtransport.DeviceBinding {
	return operationtransport.NewDeviceBinding(ThreadOperationID, ThreadOperationVersion, "thread")
}

// ThreadMCPInput preserves the existing MCP SDK schema and descriptions.
type ThreadMCPInput struct {
	Request string `json:"request" jsonschema:"request ID for the thread"`
	Text    string `json:"text,omitempty" jsonschema:"comment to add to the thread"`
}

// ThreadInput preserves whether optional text was omitted or explicitly empty.
type ThreadInput struct {
	Request string  `json:"request"`
	Text    *string `json:"text,omitempty"`
}

func (in ThreadInput) JSON() (json.RawMessage, error) { return json.Marshal(in) }

// ParseThreadCLI is the registered command's actual flag/positional grammar.
func ParseThreadCLI(args []string) (ThreadInput, error) {
	flags := flag.NewFlagSet(ThreadCLIName, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	text := flags.String("text", "", "comment text")
	if err := flags.Parse(args); err != nil {
		return ThreadInput{}, err
	}
	if flags.NArg() != 1 {
		return ThreadInput{}, errors.New("usage: agentctl network-thread [--text TEXT] REQUEST")
	}
	var selected *string
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "text" {
			selected = text
		}
	})
	return ThreadInput{Request: flags.Arg(0), Text: selected}, nil
}
