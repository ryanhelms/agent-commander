package provider

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	model "agent-acp.local/sdks/go/model"
	"agentcommander/internal/service"
)

// Claude identifies a model request error on an assistant envelope, separately
// from prose, failed tool results, and failed turn results.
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

// Only the documented content field supplies a preview. Hook stdout, commands,
// and raw provider payloads are never carried onto the console event.
func claudeHookSignal(raw []byte) (service.ConsoleEvent, bool) {
	var frame struct {
		Type, Subtype string
		Content       json.RawMessage
		Attachment    struct {
			Type    string
			Content json.RawMessage
		}
	}
	if json.Unmarshal(raw, &frame) != nil {
		return service.ConsoleEvent{}, false
	}
	var signal string
	var payload json.RawMessage
	switch frame.Type {
	case "system":
		signal, payload = frame.Subtype, frame.Content
	case "attachment":
		signal, payload = frame.Attachment.Type, frame.Attachment.Content
	}
	switch signal {
	case service.ProviderHookSystemMessage, service.ProviderHookNonBlockingError:
	case "hook_blocking_error":
		signal = service.ProviderHookBlocked
	default:
		return service.ConsoleEvent{}, false
	}
	var content string
	_ = json.Unmarshal(payload, &content)
	return service.ConsoleEvent{Kind: "output", Text: claudeSignalPreview(content, false), ProviderSignal: signal}, true
}

func claudeSignalPreview(text string, firstSentence bool) string {
	text = strings.TrimSpace(consoleText(text))
	if firstSentence {
		for index, ch := range text {
			if ch == '\n' {
				text = text[:index]
				break
			}
			if ch == '.' || ch == '!' || ch == '?' {
				next, _ := utf8.DecodeRuneInString(text[index+1:])
				if index+1 == len(text) || unicode.IsSpace(next) {
					text = text[:index+1]
					break
				}
			}
		}
	}
	return strings.TrimSpace(previewPrefix(text, service.MaxProviderSignalBytes))
}

func replayClaudeSignal(obs *model.Observation) (service.ConsoleEvent, bool) {
	source := obs.GetSourceRecord()
	if source == nil {
		source = obs.GetExtension()
	}
	if source.GetMediaType() != "application/json" {
		return service.ConsoleEvent{}, false
	}
	switch source.GetType() {
	case "claude.history.message", "claude.journal.system", "claude.journal.attachment":
		if event, ok := claudeHookSignal(source.GetData()); ok {
			return event, true
		}
	}
	switch source.GetType() {
	case "claude.history.message", "claude.journal.assistant", "claude.message":
	default:
		return service.ConsoleEvent{}, false
	}
	var frame streamEvent
	if json.Unmarshal(source.GetData(), &frame) != nil || !frame.claudeAPIError() {
		return service.ConsoleEvent{}, false
	}
	event := service.ConsoleEvent{Kind: "output", ProviderSignal: service.ProviderModelAPIError}
	if value := obs.GetText(); value != nil {
		if value.GetSpeaker() != model.Speaker_SPEAKER_ASSISTANT {
			return service.ConsoleEvent{}, false
		}
		event.Kind, event.Text = "text", claudeSignalPreview(value.GetText(), true)
		return event, true
	}
	for _, block := range messageBlocks(frame.Message) {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			event.Text = claudeSignalPreview(block.Text, true)
			break
		}
	}
	return event, true
}
