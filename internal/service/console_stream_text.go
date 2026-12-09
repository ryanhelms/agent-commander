package service

import "slices"

// Keep deltas in bounded text segments and count an archived ACP reply as
// one preview item even when each of its chunks has its own source cursor.
func appendConsoleEvents(retained, incoming []ConsoleEvent) []ConsoleEvent {
	previousCount := len(retained)
	for i := range incoming {
		event := &incoming[i]
		last := len(retained) - 1
		if last >= 0 && extendsConsoleText(retained[last], *event) {
			if len(retained) == previousCount {
				// Workspace and operation readers may hold the former slice.
				retained = slices.Clone(retained)
				previousCount = 0
			}
			if event.TextOp == "replace" {
				retained[last].Text, retained[last].TextOp = event.Text, event.TextOp
				retained[last].ProviderSignal = event.ProviderSignal
			} else {
				retained[last].Text += event.Text
			}
			event.Sequence = retained[last].Sequence
			continue
		}
		event.Sequence = 1
		if last >= 0 {
			event.Sequence += retained[last].Sequence
		}
		retained = append(retained, *event)
	}
	if len(retained) > consoleEventWindow {
		start := consolePreviewStart(retained)
		if start > 0 {
			retained = slices.Clone(retained[start:])
		}
	}
	return retained
}

func extendsConsoleText(previous, next ConsoleEvent) bool {
	const segmentBytes = 16 << 10
	fits := len(previous.Text)+len(next.Text) <= segmentBytes
	if previous.ACP == nil && next.ACP == nil && previous.TextID != "" &&
		previous.TextID == next.TextID && previous.Kind == next.Kind {
		return next.TextOp == "replace" || next.TextOp == "append" && previous.ProviderSignal == "" && fits
	}
	a, b := previous.ACP, next.ACP
	return fits && joinsACPText(previous, next) && a.MessageOp == "" && b.MessageOp == "" &&
		a.Cursor == "" && b.Cursor == ""
}

// An addressed ACP message and adjacent ordinary chunks can grow across
// hundreds of source records. Keep each original sequence within the byte
// and record caps so the projected reply keeps its opening and source links.
func consolePreviewStart(events []ConsoleEvent) int {
	const maxRecords = 2048
	const maxTextBytes = consoleEventWindow * (17 << 10)
	oldest := max(0, len(events)-maxRecords)
	start, items, size := len(events), 0, 0
	for start > oldest {
		event := events[start-1]
		if size+len(event.Text) > maxTextBytes {
			break
		}
		joins := start < len(events) && joinsACPText(event, events[start])
		if !joins {
			if items == consoleEventWindow {
				break
			}
			items++
		}
		size += len(event.Text)
		start--
	}
	return start
}

func joinsACPText(previous, next ConsoleEvent) bool {
	if !acpReplyText(previous) || !acpReplyText(next) {
		return false
	}
	a, b := previous.ACP, next.ACP
	return a.Kind == b.Kind && a.TurnID == b.TurnID && a.MessageID == b.MessageID
}

func acpReplyText(event ConsoleEvent) bool {
	a := event.ACP
	return event.Kind == "text" && a != nil && a.Source == "live" &&
		a.ContentType == "text" && a.TurnID != "" &&
		(a.Kind == "agent_message_chunk" || a.Kind == "agent_message" && a.MessageID != "" && a.MessageOp != "")
}
