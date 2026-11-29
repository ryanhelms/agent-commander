package provider

import (
	"encoding/json"
	"strings"

	model "agent-acp.local/sdks/go/model"
	"agentcommander/internal/acpprocessor"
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
	subject, _ := acpPermissionToolCall(event.GetSourceRecord(), v2)
	return consoleToolID(subject.ID)
}

type acpPermissionTool struct {
	ID                          string `json:"toolCallId"`
	Name, Kind, Title, RawInput json.RawMessage
}

func acpPermissionToolCall(source *model.Extension, v2 bool) (acpPermissionTool, string) {
	if source.GetType() != acpPermissionSource {
		return acpPermissionTool{}, ""
	}
	var request struct {
		SessionID json.RawMessage
		ToolCall  acpPermissionTool
		Subject   struct {
			Type     string
			ToolCall acpPermissionTool
		}
	}
	if json.Unmarshal(source.GetData(), &request) != nil {
		return acpPermissionTool{}, ""
	}
	var session string
	_ = json.Unmarshal(request.SessionID, &session)
	if !v2 {
		return request.ToolCall, session
	}
	if request.Subject.Type == "tool_call" {
		return request.Subject.ToolCall, session
	}
	return acpPermissionTool{}, ""
}

// The approval request can carry a plan even when the earlier tool update did
// not. Attach only that plan to the exact tool the scoped request names.
func acpApprovalToolDetail(event *model.Observation, v2 bool) *service.ToolDetail {
	source := event.GetSourceRecord()
	if event.GetInput().GetRequestId() == "" || source.GetMediaType() != "application/json" {
		return nil
	}
	tool, session := acpPermissionToolCall(source, v2)
	if session == "" || session != event.GetSession().GetSessionId() || !validActivityKey(tool.ID, 256) {
		return nil
	}
	var name, kind, title string
	_ = json.Unmarshal(tool.Name, &name)
	_ = json.Unmarshal(tool.Kind, &kind)
	_ = json.Unmarshal(tool.Title, &title)
	if acpNativeFormToolName(name, kind) == "" {
		return nil
	}
	detail := &service.ToolDetail{Kind: "tool", Key: tool.ID, Name: name, Title: title, ToolKind: kind}
	if name == "ExitPlanMode" {
		var plan struct {
			Markdown string `json:"plan"`
		}
		if len(tool.RawInput) <= service.MaxToolDetailField && json.Unmarshal(tool.RawInput, &plan) == nil &&
			strings.TrimSpace(plan.Markdown) != "" {
			raw, err := json.Marshal(plan)
			if err == nil && len(raw) <= service.MaxToolDetailField {
				detail.Input = string(raw)
			}
		}
	}
	return detail
}

func recordACPApprovalTool(screen *screen, observation *model.Observation, v2 bool, ref *acpprocessor.Activity) {
	detail := acpApprovalToolDetail(observation, v2)
	if detail == nil {
		return
	}
	screen.recordDetailed(service.ConsoleEvent{
		Kind: "tool_update", ToolID: detail.Key, Name: detail.Name, ACP: ref,
	}, detail)
}
