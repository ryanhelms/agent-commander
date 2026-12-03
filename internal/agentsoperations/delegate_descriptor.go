package agentsoperations

import "encoding/json"

// DelegateDescriptor returns the Agents-owned versioned contribution.
func DelegateDescriptor() json.RawMessage {
	return json.RawMessage(`{
  "id": "commander.agents.delegate",
  "version": 1,
  "description": "Delegate an assignment to a worker in a run.",
  "input_schema": {
    "type": "object",
    "required": ["run_id", "name", "task"],
    "properties": {
      "run_id": {"type": "string"},
      "parent_id": {"type": "string"},
      "name": {"type": "string"},
      "task": {"type": "string"},
      "client": {"type": "string"},
      "host": {"type": "string"},
      "kind": {"type": "string", "enum": ["", "research", "review", "coding"]},
      "idempotency_key": {"type": "string"}
    }
  },
  "result_schema": {"type": "object", "required": ["id"], "properties": {"id": {"type": "string"}}},
  "error_schema": {"type": "object"},
  "authority": {"action": "agent.delegate"},
  "retry": "idempotency_key",
  "progress": "none"
}`)
}
