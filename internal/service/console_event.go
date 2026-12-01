package service

import "agentcommander/internal/acpprocessor"

const (
	ProviderModelAPIError        = "model_api_error"
	ProviderHookSystemMessage    = "hook_system_message"
	ProviderHookNonBlockingError = "hook_non_blocking_error"
	ProviderHookBlocked          = "hook_blocked"
	MaxProviderSignalBytes       = 512
)

// ConsoleEvent preserves a provider event for structured conversation views.
type ConsoleEvent struct {
	ACP      *acpprocessor.Activity `json:"acp,omitempty"`
	Sequence int                    `json:"sequence"`
	Kind     string                 `json:"kind"`
	ToolID   string                 `json:"tool_id,omitempty"`
	// Only the validated request or operation ID from a Commander call's ACP raw input.
	CommanderInput string `json:"commander_input,omitempty"`
	Name           string `json:"name,omitempty"`
	Phase          string `json:"phase,omitempty"`
	Text           string `json:"text,omitempty"`
	ProviderSignal string `json:"provider_signal,omitempty"`
	// TextID addresses one provider text block across console events. TextOp
	// appends to or replaces that block's displayed text.
	TextID string `json:"text_id,omitempty"`
	TextOp string `json:"text_op,omitempty"`
}

func (event ConsoleEvent) validProviderSignal() bool {
	if event.ProviderSignal == "" {
		return true
	}
	if len(event.Text) > MaxProviderSignalBytes || event.ToolID != "" {
		return false
	}
	_, _, op := event.textAddress()
	switch event.ProviderSignal {
	case ProviderModelAPIError:
		return (event.Kind == "text" || event.Kind == "output") && (op == "" || op == "replace")
	case ProviderHookSystemMessage, ProviderHookNonBlockingError, ProviderHookBlocked:
		return event.Kind == "output" && op == ""
	default:
		return false
	}
}

// validTextStream accepts an optional addressed text operation. The address
// is independent of ACP, so a provider never supplies ACP provenance it does
// not have.
func (event ConsoleEvent) validTextStream() bool {
	if event.TextID == "" && event.TextOp == "" {
		return true
	}
	if event.TextID == "" || len(event.TextID) > 256 || (event.TextOp != "append" && event.TextOp != "replace") {
		return false
	}
	if event.ACP != nil && event.ACP.MessageOp != "" {
		return false
	}
	switch event.Kind {
	case "text", "thinking", "output":
		return true
	default:
		return false
	}
}

// textAddress returns the addressed-message identity shared by ACP message
// operations and provider text streams, with the ACP source only when present.
func (event ConsoleEvent) textAddress() (namespace, id, op string) {
	if a := event.ACP; a != nil && a.MessageOp != "" && a.MessageID != "" {
		return "acp:" + a.Kind, a.MessageID, a.MessageOp
	}
	if event.TextOp != "" && event.TextID != "" {
		return "stream", event.TextID, event.TextOp
	}
	return "", "", ""
}

func (event ConsoleEvent) ToolFailure() string {
	switch event.Phase {
	case "failed", "declined", "cancelled", "interrupted":
		return "Tool " + event.Phase + "."
	default:
		return ""
	}
}

func (event ConsoleEvent) TerminalText() string {
	switch event.Kind {
	case "thinking":
		return "Thinking · " + event.Text
	case "tool_call":
		line := "→ " + event.Name
		if event.Phase != "" && event.Phase != "tool_call" {
			line += " [" + event.Phase + "]"
		}
		if event.Text != "" {
			line += "\n" + event.Text
		}
		return line
	case "tool_update":
		line := "Tool " + event.ToolID
		if event.Phase != "" && event.Phase != "tool_call_update" {
			line += " [" + event.Phase + "]"
		}
		if event.Text != "" {
			line += "\n" + event.Text
		}
		return line
	case "tool_result":
		if event.Text == "" {
			if failure := event.ToolFailure(); failure != "" {
				return failure
			}
			return "Tool " + event.ToolID + " completed."
		}
		return event.Text
	default:
		return event.Text
	}
}
