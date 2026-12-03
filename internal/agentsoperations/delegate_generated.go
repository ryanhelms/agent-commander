// Code generated from internal/agentsoperations/delegate_bindings.json by make generate. DO NOT EDIT.

package agentsoperations

import "encoding/json"

const (
	DelegateCLIName        = "delegate"
	DelegateCodingCLIName  = "delegate-coding"
	DelegateMCPName        = "commander_delegate"
	DelegateMCPDescription = "Launch a managed worker under your assignment in this run."
)

const (
	ProtectedDelegateCLIName        = "delegate-protected"
	ProtectedDelegateMCPName        = "commander_delegate_protected"
	ProtectedDelegateMCPDescription = "Request protected delegation. The service may report that protected execution is unavailable."
	ProtectedDelegateRouteSuffix    = "/delegations-v2"
)

func DelegateDescriptor() json.RawMessage {
	return json.RawMessage("{\n  \"id\": \"commander.agents.delegate\",\n  \"version\": 1,\n  \"description\": \"Delegate an assignment to a worker in a run.\",\n  \"input_schema\": {\n    \"type\": \"object\",\n    \"required\": [\n      \"run_id\",\n      \"name\",\n      \"task\"\n    ],\n    \"properties\": {\n      \"run_id\": {\n        \"type\": \"string\"\n      },\n      \"parent_id\": {\n        \"type\": \"string\"\n      },\n      \"name\": {\n        \"type\": \"string\"\n      },\n      \"task\": {\n        \"type\": \"string\"\n      },\n      \"client\": {\n        \"type\": \"string\"\n      },\n      \"host\": {\n        \"type\": \"string\"\n      },\n      \"kind\": {\n        \"type\": \"string\",\n        \"enum\": [\n          \"\",\n          \"research\",\n          \"review\",\n          \"coding\"\n        ]\n      },\n      \"idempotency_key\": {\n        \"type\": \"string\"\n      }\n    }\n  },\n  \"result_schema\": {\n    \"type\": \"object\",\n    \"required\": [\n      \"id\"\n    ],\n    \"properties\": {\n      \"id\": {\n        \"type\": \"string\"\n      }\n    }\n  },\n  \"error_schema\": {\n    \"type\": \"object\"\n  },\n  \"authority\": {\n    \"action\": \"agent.delegate\"\n  },\n  \"retry\": \"idempotency_key\",\n  \"progress\": \"none\"\n}")
}

const ProtectedDelegateVersion = 2

func ProtectedDelegateDescriptor() json.RawMessage {
	return json.RawMessage("{\n  \"id\": \"commander.agents.delegate\",\n  \"version\": 2,\n  \"description\": \"Request protected delegation; the service may report that protected execution is unavailable.\",\n  \"input_schema\": {\n    \"type\": \"object\",\n    \"additionalProperties\": false,\n    \"required\": [\n      \"run_id\",\n      \"name\",\n      \"task\"\n    ],\n    \"properties\": {\n      \"run_id\": {\n        \"type\": \"string\",\n        \"minLength\": 1,\n        \"description\": \"A valid local API identifier segment: not dot or dot-dot and no slash, backslash, question mark, hash, or percent.\"\n      },\n      \"parent_id\": {\n        \"type\": \"string\"\n      },\n      \"name\": {\n        \"type\": \"string\",\n        \"minLength\": 1,\n        \"description\": \"Must contain a non-whitespace character after Unicode whitespace trimming.\"\n      },\n      \"task\": {\n        \"type\": \"string\",\n        \"minLength\": 1,\n        \"description\": \"Must contain a non-whitespace character after Unicode whitespace trimming.\"\n      },\n      \"client\": {\n        \"type\": \"string\",\n        \"description\": \"requested client\"\n      },\n      \"host\": {\n        \"type\": \"string\",\n        \"description\": \"requested host\"\n      },\n      \"kind\": {\n        \"type\": \"string\",\n        \"description\": \"research, review, or coding\",\n        \"enum\": [\n          \"\",\n          \"research\",\n          \"review\",\n          \"coding\"\n        ]\n      },\n      \"idempotency_key\": {\n        \"type\": \"string\",\n        \"description\": \"Request idempotency key; at most 256 UTF-8 bytes. Empty is omitted.\"\n      }\n    }\n  },\n  \"result_schema\": {\n    \"type\": \"object\"\n  },\n  \"error_schema\": {\n    \"type\": \"object\"\n  },\n  \"authority\": {\n    \"action\": \"agent.delegate\"\n  },\n  \"retry\": \"none\",\n  \"progress\": \"none\"\n}")
}

type DelegateInput struct {
	Name   string `json:"name"`
	Task   string `json:"task"`
	Client string `json:"client,omitempty" jsonschema:"choose an available client for this worker; omit to inherit the run's client"`
	Host   string `json:"host,omitempty" jsonschema:"configured SSH host alias; omit for this Mac"`
	Kind   string `json:"kind,omitempty" jsonschema:"research, review, or coding; coding uses an isolated Git worktree"`
	Key    string `json:"idempotency_key,omitempty" jsonschema:"reuse this key when retrying the same delegation"`
}

type ProtectedDelegateInput struct {
	Name   string `json:"name"`
	Task   string `json:"task"`
	Client string `json:"client,omitempty" jsonschema:"requested client"`
	Host   string `json:"host,omitempty" jsonschema:"requested host"`
	Kind   string `json:"kind,omitempty" jsonschema:"research, review, or coding"`
	Key    string `json:"idempotency_key,omitempty" jsonschema:"Request idempotency key; at most 256 UTF-8 bytes. Empty is omitted."`
}

func ProtectedDelegateMCPSchema() json.RawMessage {
	return json.RawMessage("{\"additionalProperties\":false,\"properties\":{\"client\":{\"description\":\"requested client\",\"type\":\"string\"},\"host\":{\"description\":\"requested host\",\"type\":\"string\"},\"idempotency_key\":{\"description\":\"Request idempotency key; at most 256 UTF-8 bytes. Empty is omitted.\",\"type\":\"string\"},\"kind\":{\"description\":\"research, review, or coding\",\"enum\":[\"\",\"research\",\"review\",\"coding\"],\"type\":\"string\"},\"name\":{\"description\":\"Must contain a non-whitespace character after Unicode whitespace trimming.\",\"minLength\":1,\"type\":\"string\"},\"task\":{\"description\":\"Must contain a non-whitespace character after Unicode whitespace trimming.\",\"minLength\":1,\"type\":\"string\"}},\"required\":[\"name\",\"task\"],\"type\":\"object\"}")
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
