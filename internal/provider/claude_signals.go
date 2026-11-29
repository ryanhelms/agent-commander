package provider

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	model "agent-acp.local/sdks/go/model"
	"agentcommander/internal/service"
)

// Claude identifies a model request error on the assistant envelope, separately
// from assistant prose and from failed tool or turn results.
func (frame streamEvent) claudeAPIError() bool {
	if frame.Type != "assistant" {
		return false
	}
	if string(frame.APIError) == "true" {
		return true
	}
	var kind string
	if json.Unmarshal(frame.AssistantError, &kind) != nil {
		return false
	}
	switch kind {
	case "authentication_failed", "oauth_org_not_allowed", "account_on_hold", "verification_required",
		"billing_error", "rate_limit", "overloaded", "invalid_request", "model_not_found", "server_error",
		"unknown", "max_output_tokens", "cloud_credential_error":
		return true
	default:
		return false
	}
}

func claudeHookSignal(raw []byte) (service.ConsoleEvent, bool) {
	var frame struct {
		Type, Subtype, Content string
		Attachment             struct{ Type, Content string }
	}
	if json.Unmarshal(raw, &frame) != nil {
		return service.ConsoleEvent{}, false
	}
	var signal, content string
	switch frame.Type {
	case "system":
		signal, content = frame.Subtype, frame.Content
	case "attachment":
		signal, content = frame.Attachment.Type, frame.Attachment.Content
	}
	switch signal {
	case service.ProviderHookSystemMessage, service.ProviderHookNonBlockingError:
	case "hook_blocking_error":
		signal = service.ProviderHookBlocked
	default:
		return service.ConsoleEvent{}, false
	}
	return service.ConsoleEvent{Kind: "output", Text: claudeSignalPreview(content, false), ProviderSignal: signal}, true
}

// Raw hook stdout, commands and API payloads remain in their original source.
func claudeSignalPreview(text string, firstSentence bool) string {
	text = strings.TrimSpace(consoleText(text))
	if firstSentence {
		for i, ch := range text {
			if ch == '\n' {
				text = text[:i]
				break
			}
			if ch == '.' || ch == '!' || ch == '?' {
				next, _ := utf8.DecodeRuneInString(text[i+1:])
				if i+1 == len(text) || unicode.IsSpace(next) {
					text = text[:i+1]
					break
				}
			}
		}
	}
	return strings.TrimSpace(previewPrefix(text, 512))
}

func retainedClaudeSignal(obs *model.Observation) (service.ConsoleEvent, bool) {
	source := obs.GetSourceRecord()
	if source == nil {
		source = obs.GetExtension()
	}
	switch source.GetType() {
	case "claude.history.message", "claude.journal.system", "claude.journal.attachment":
		if event, ok := claudeHookSignal(source.GetData()); ok {
			return event, true
		}
	}
	if obs.GetText() == nil && (obs.GetExtension().GetType() == "claude.journal.assistant" ||
		obs.GetExtension().GetType() == "claude.message") && retainedClaudeModelError(obs) {
		var frame streamEvent
		_ = json.Unmarshal(source.GetData(), &frame)
		var detail string
		for _, block := range messageBlocks(frame.Message) {
			if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
				detail = block.Text
				break
			}
		}
		return service.ConsoleEvent{Kind: "output", Text: claudeSignalPreview(detail, true),
			ProviderSignal: service.ProviderModelAPIError}, true
	}
	return service.ConsoleEvent{}, false
}

func retainedClaudeModelError(obs *model.Observation) bool {
	source := obs.GetSourceRecord()
	if source == nil {
		source = obs.GetExtension()
	}
	if source.GetType() != "claude.history.message" && source.GetType() != "claude.journal.assistant" {
		return false
	}
	var frame streamEvent
	return json.Unmarshal(source.GetData(), &frame) == nil && frame.claudeAPIError()
}
