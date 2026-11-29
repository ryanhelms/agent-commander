package service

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
