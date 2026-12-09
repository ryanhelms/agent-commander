package main

import (
	"reflect"
	"testing"

	"agentcommander/internal/workspaceoperations"
)

func TestWorkingRootCLIUsesFixedOperationRequests(t *testing.T) {
	for _, resource := range []struct{ name, plural string }{{"workspace", "workspaces"}, {"project", "projects"}} {
		for _, action := range []string{"get", "set"} {
			for _, root := range []string{"", "/fixture"} {
				if action == "get" && root != "" {
					continue
				}
				args := []string{resource.name, "root", action, "identifier", "host"}
				var value *string
				if action == "set" {
					args = append(args, root)
					value = &root
				}
				command, ok := findCommand(resource.name)
				if !ok {
					t.Fatal("missing command")
				}
				got, err := command.call(args)
				if err != nil {
					t.Fatal(err)
				}
				method, path, input, err := workspaceoperations.RootRequest(workspaceoperations.RootResource(resource.plural), "identifier", "host", value)
				if err != nil || got.method != method || got.path != path || !reflect.DeepEqual(got.input, input) {
					t.Fatalf("%v: got %+v; want %s %s %v (%v)", args, got, method, path, input, err)
				}
			}
		}
	}
	for _, args := range [][]string{{"project", "root", "set", "p", "host"}, {"workspace", "root", "get", "../bad", "host"}, {"workspace", "root", "get", "ws", "a/b"}} {
		command, _ := findCommand(args[0])
		if _, err := command.call(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	// Owner MCP parity remains unresolved: the managed MCP server has no owner transport.
}
