package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode"

	model "agent-acp.local/sdks/go/model"
	"agentcommander/internal/acpprocessor"
	"agentcommander/internal/service"
)

const acpPermissionSource = "acp.permission_request"

// The SDK's portable offer is authoritative. Enrich it from the original
// request attached to the same observation without restoring filtered options.
func acpPermissionChoices(event *model.Observation) []service.QuestionChoice {
	options := event.GetInput().GetChoices()
	kinds := acpPermissionKinds(event)
	choices := make([]service.QuestionChoice, 0, len(options))
	for _, option := range options {
		id := option.GetId()
		choices = append(choices, service.QuestionChoice{ID: id, Label: option.GetLabel(), Kind: kinds[id]})
	}
	return choices
}

type scopedACPPermission struct {
	SessionID string
	Options   json.RawMessage
	ToolCall  json.RawMessage
	Subject   struct {
		Type     string
		ToolCall json.RawMessage
	}
}

func readScopedACPPermission(event *model.Observation) *scopedACPPermission {
	source := event.GetSourceRecord()
	if event.GetInput().GetRequestId() == "" || source.GetType() != acpPermissionSource || source.GetMediaType() != "application/json" {
		return nil
	}
	var request scopedACPPermission
	if json.Unmarshal(source.GetData(), &request) != nil || request.SessionID == "" ||
		request.SessionID != event.GetSession().GetSessionId() {
		return nil
	}
	return &request
}

func acpPermissionKinds(event *model.Observation) map[string]string {
	request := readScopedACPPermission(event)
	var options []struct{ OptionID, Kind string }
	if request == nil || json.Unmarshal(request.Options, &options) != nil {
		return nil
	}
	kinds := make(map[string]string, len(options))
	for _, option := range options {
		if _, duplicate := kinds[option.OptionID]; duplicate {
			kinds[option.OptionID] = ""
			continue
		}
		kinds[option.OptionID] = service.PermissionChoiceKind(option.Kind)
	}
	return kinds
}

// An approval subject can supply a plan that was absent from the earlier tool
// update. Read its exact scoped payload before posting the question.
func acpApprovalTool(event *model.Observation, v2 bool) *service.ToolDetail {
	request := readScopedACPPermission(event)
	if request == nil {
		return nil
	}
	raw := request.ToolCall
	if v2 {
		if request.Subject.Type != "tool_call" {
			return nil
		}
		raw = request.Subject.ToolCall
	}
	var tool struct {
		ToolCallID, Name, Kind string
		RawInput               json.RawMessage
	}
	if json.Unmarshal(raw, &tool) != nil || strings.TrimSpace(tool.ToolCallID) == "" ||
		strings.ContainsFunc(tool.ToolCallID, unicode.IsControl) {
		return nil
	}
	name := acpNativeFormToolName(tool.Name, tool.Kind)
	if name == "" {
		return nil
	}
	detail := &service.ToolDetail{Kind: "tool", Key: tool.ToolCallID, Name: name, ToolKind: tool.Kind}
	if name == "ExitPlanMode" {
		detail.Input = acpApprovalPlanInput(tool.RawInput)
	}
	return detail
}

// The question carries a digest of the exact displayed Markdown. The text
// itself stays in the owner-scoped tool detail.
func acpApprovalPlanDigest(detail *service.ToolDetail) string {
	if detail == nil || detail.Name != "ExitPlanMode" || detail.Input == "" {
		return ""
	}
	var plan struct {
		Markdown string `json:"plan"`
	}
	if json.Unmarshal([]byte(detail.Input), &plan) != nil || strings.TrimSpace(plan.Markdown) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(plan.Markdown))
	return hex.EncodeToString(sum[:])
}

func recordACPApprovalTool(screen *screen, detail *service.ToolDetail, question service.Question, ref *acpprocessor.Activity) {
	if detail == nil || question.Status != "pending" || consoleToolID(detail.Key) != question.ProviderToolCallID {
		return
	}
	screen.recordDetailed(service.ConsoleEvent{Kind: "tool_update", ToolID: detail.Key, Name: detail.Name, ACP: ref}, detail)
}

// Only the explicitly supplied plan enters the owner-scoped detail. Keep
// other arguments in the original permission record.
func acpApprovalPlanInput(raw json.RawMessage) string {
	if len(raw) > service.MaxToolDetailField {
		return ""
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ""
	}
	var plan struct {
		Markdown string `json:"plan"`
	}
	if json.Unmarshal(fields["plan"], &plan.Markdown) != nil || strings.TrimSpace(plan.Markdown) == "" {
		return ""
	}
	encoded, err := json.Marshal(plan)
	if err != nil || len(encoded) > service.MaxToolDetailField {
		return ""
	}
	return string(encoded)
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
