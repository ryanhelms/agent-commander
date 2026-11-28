package service

import "slices"

// Keep deltas in bounded text segments so a sustained reply
// does not evict its own opening just because it crosses many flushes.
// Each archived ACP source keeps its original event and cursor.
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
		retained = slices.Clone(retained[len(retained)-consoleEventWindow:])
	}
	return retained
}

func extendsConsoleText(previous, next ConsoleEvent) bool {
	const segmentBytes = 16 << 10
	fits := len(previous.Text)+len(next.Text) <= segmentBytes
	if previous.ACP == nil && next.ACP == nil && previous.TextID != "" &&
		previous.TextID == next.TextID && previous.Kind == next.Kind {
		return next.TextOp == "replace" || next.TextOp == "append" && fits
	}
	a, b := previous.ACP, next.ACP
	return fits && ordinaryACPText(previous) && ordinaryACPText(next) && a.TurnID == b.TurnID
}

func ordinaryACPText(event ConsoleEvent) bool {
	a := event.ACP
	return event.Kind == "text" && a != nil && a.Source == "live" &&
		a.Kind == "agent_message_chunk" && a.ContentType == "text" && a.TurnID != "" &&
		a.Cursor == "" && a.MessageID == "" && a.MessageOp == ""
}
