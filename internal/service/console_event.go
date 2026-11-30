package service

const (
	ProviderModelAPIError        = "model_api_error"
	ProviderHookSystemMessage    = "hook_system_message"
	ProviderHookNonBlockingError = "hook_non_blocking_error"
	ProviderHookBlocked          = "hook_blocked"
)

func (event ConsoleEvent) validProviderSignal() bool {
	if event.ProviderSignal == "" {
		return true
	}
	if len(event.Text) > 512 || event.ToolID != "" {
		return false
	}
	switch event.ProviderSignal {
	case ProviderModelAPIError:
		return event.Kind == "text" || event.Kind == "output"
	case ProviderHookSystemMessage, ProviderHookNonBlockingError, ProviderHookBlocked:
		return event.Kind == "output" && event.TextOp == "" && event.TextID == ""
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

// Native form names carry meaning that later ACP progress titles do not.
func revisedToolName(previous, reported string) string {
	if reported == "" {
		return previous
	}
	switch previous {
	case "ExitPlanMode", "AskUserQuestion", "request_user_input":
		return previous
	default:
		return reported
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
