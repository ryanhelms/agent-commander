package provider

import (
	"encoding/json"

	model "agent-acp.local/sdks/go/model"
	"agentcommander/internal/service"
)

const acpPermissionSource = "acp.permission_request"

// The portable choices are authoritative because the SDK can filter permissions
// by policy. Add metadata by ID without exposing choices that were filtered out.
func acpPermissionChoices(event *model.Observation) []service.QuestionChoice {
	options := event.GetInput().GetChoices()
	kinds := acpPermissionKinds(event.GetSourceRecord())
	choices := make([]service.QuestionChoice, 0, len(options))
	for _, option := range options {
		id := option.GetId()
		choices = append(choices, service.QuestionChoice{ID: id, Label: option.GetLabel(), Kind: kinds[id]})
	}
	return choices
}

func acpPermissionKinds(source *model.Extension) map[string]string {
	if source.GetType() != acpPermissionSource {
		return nil
	}
	var request struct {
		Options []struct{ OptionID, Kind string }
	}
	if json.Unmarshal(source.GetData(), &request) != nil {
		return nil
	}
	kinds := make(map[string]string, len(request.Options))
	for _, option := range request.Options {
		if _, duplicate := kinds[option.OptionID]; duplicate {
			kinds[option.OptionID] = ""
			continue
		}
		switch option.Kind {
		case "allow_once", "allow_always", "reject_once", "reject_always":
			kinds[option.OptionID] = option.Kind
		default:
			kinds[option.OptionID] = ""
		}
	}
	return kinds
}

// The scoped permission's own ACP source supplies its subject. The portable
// input request carries choices and a request ID independently of the tool.
func acpPermissionToolCallID(event *model.Observation, v2 bool) string {
	source := event.GetSourceRecord()
	if source.GetType() != acpPermissionSource {
		return ""
	}
	type toolCall struct {
		ID string `json:"toolCallId"`
	}
	var request struct {
		ToolCall toolCall
		Subject  struct {
			Type     string
			ToolCall toolCall
		}
	}
	if json.Unmarshal(source.GetData(), &request) != nil {
		return ""
	}
	if !v2 {
		return consoleToolID(request.ToolCall.ID)
	}
	if request.Subject.Type == "tool_call" {
		return consoleToolID(request.Subject.ToolCall.ID)
	}
	return ""
}
