package main

import (
	"testing"
)

func TestRegisteredDelegateOptionsDriveActualRequests(t *testing.T) {
	for _, name := range []string{"delegate", "delegate-coding"} {
		t.Run(name, func(t *testing.T) {
			cmd, ok := findCommand(name)
			if !ok || cmd.options == nil || cmd.call == nil {
				t.Fatal("missing registered command or option discovery")
			}
			options, err := cmd.options()
			if err != nil {
				t.Fatal(err)
			}
			if len(options) != 4 {
				t.Fatalf("unexpected option count: %+v", options)
			}
			for _, option := range options {
				value := "fixture-value"
				if option.Field == "kind" && name == "delegate-coding" {
					value = "coding"
				}
				call, err := cmd.call([]string{name, "--" + option.Name, value, "run", "parent", "reader", "task"})
				payload, ok := call.input.(map[string]string)
				if err != nil || !ok || call.method != "POST" || call.path != "/v1/runs/run/workers" || payload[option.Field] != value || payload["parent_id"] != "parent" {
					t.Fatalf("option %+v not forwarded: %+v (%v)", option, call, err)
				}
			}
		})
	}
}
