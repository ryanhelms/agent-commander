// Code generated from internal/agentsoperations/delegate_bindings.json by make generate. DO NOT EDIT.

package agentsoperations

import "encoding/json"

const (
	DelegateCLIName        = "delegate"
	DelegateCodingCLIName  = "delegate-coding"
	DelegateMCPName        = "commander_delegate"
	DelegateMCPDescription = "Launch a managed worker under your assignment in this run."
)

func DelegateDescriptor() json.RawMessage {
	return json.RawMessage("{\n  \"id\": \"commander.agents.delegate\",\n  \"version\": 1,\n  \"description\": \"Delegate an assignment to a worker in a run.\",\n  \"input_schema\": {\n    \"type\": \"object\",\n    \"required\": [\n      \"run_id\",\n      \"name\",\n      \"task\"\n    ],\n    \"properties\": {\n      \"run_id\": {\n        \"type\": \"string\"\n      },\n      \"parent_id\": {\n        \"type\": \"string\"\n      },\n      \"name\": {\n        \"type\": \"string\"\n      },\n      \"task\": {\n        \"type\": \"string\"\n      },\n      \"client\": {\n        \"type\": \"string\"\n      },\n      \"host\": {\n        \"type\": \"string\"\n      },\n      \"kind\": {\n        \"type\": \"string\",\n        \"enum\": [\n          \"\",\n          \"research\",\n          \"review\",\n          \"coding\"\n        ]\n      },\n      \"idempotency_key\": {\n        \"type\": \"string\"\n      }\n    }\n  },\n  \"result_schema\": {\n    \"type\": \"object\",\n    \"required\": [\n      \"id\"\n    ],\n    \"properties\": {\n      \"id\": {\n        \"type\": \"string\"\n      }\n    }\n  },\n  \"error_schema\": {\n    \"type\": \"object\"\n  },\n  \"authority\": {\n    \"action\": \"agent.delegate\"\n  },\n  \"retry\": \"idempotency_key\",\n  \"progress\": \"none\"\n}")
}

type DelegateInput struct {
	Name   string `json:"name"`
	Task   string `json:"task"`
	Client string `json:"client,omitempty" jsonschema:"choose an available client for this worker; omit to inherit the run's client"`
	Host   string `json:"host,omitempty" jsonschema:"configured SSH host alias; omit for this Mac"`
	Kind   string `json:"kind,omitempty" jsonschema:"research, review, or coding; coding uses an isolated Git worktree"`
	Key    string `json:"idempotency_key,omitempty" jsonschema:"reuse this key when retrying the same delegation"`
}

var delegateCLIFields = map[string]bool{
	"name":            true,
	"task":            true,
	"client":          true,
	"host":            true,
	"kind":            true,
	"idempotency_key": true,
}

func DelegateCLIInput(name, task string, values map[string]*string) DelegateInput {
	return DelegateInput{
		Name:   name,
		Task:   task,
		Client: *values["client"],
		Host:   *values["host"],
		Kind:   *values["kind"],
		Key:    *values["idempotency_key"],
	}
}

func delegateRequest(parent string, in DelegateInput, includeEmpty bool) map[string]string {
	request := map[string]string{"parent_id": parent}
	request["name"] = in.Name
	request["task"] = in.Task
	if includeEmpty || in.Client != "" {
		request["client"] = in.Client
	}
	if includeEmpty || in.Host != "" {
		request["host"] = in.Host
	}
	if includeEmpty || in.Kind != "" {
		request["kind"] = in.Kind
	}
	if includeEmpty || in.Key != "" {
		request["idempotency_key"] = in.Key
	}
	return request
}
