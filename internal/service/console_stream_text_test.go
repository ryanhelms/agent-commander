package service

import (
	"bytes"
	"strings"
	"testing"

	"agentcommander/internal/acpprocessor"
)

func TestACPTextPreviewReplacesWorkspaceMessageInPlace(t *testing.T) {
	worker := &Worker{ID: "worker", RunID: "run"}
	projection := workspaceProjection{incrementalReaders: 1}
	projection.rebuild([]*Run{{ID: worker.RunID, Workers: []*Worker{worker}}})
	activity := &acpprocessor.Activity{
		Source: "live", Kind: "agent_message_chunk", ContentType: "text", TurnID: "turn",
	}
	publish := func(pieces ...string) {
		events := make([]ConsoleEvent, 0, len(pieces))
		for _, text := range pieces {
			events = append(events, ConsoleEvent{Kind: "text", Text: text, ACP: activity})
		}
		worker.Console = appendConsoleEvents(worker.Console, events)
		projection.updateWorker(worker, "", events)
	}
	publish("**", "first")
	if got := projection.workers[worker.ID].messages; len(got) != 1 || *got[0].Content != "**first" {
		t.Fatalf("two chunks in one batch projected as %+v", got)
	}
	cursor := projection.revision
	publish(" and second**")
	frame, _, err := projection.next(cursor, true)
	if err != nil || !bytes.Contains(frame, []byte(`"op":"replace","path":"/runs/0/workers/0/messages/0"`)) ||
		!bytes.Contains(frame, []byte(`"id":"worker:1","role":"assistant","content":"**first and second**"`)) ||
		bytes.Contains(frame, []byte(`"op":"add"`)) {
		t.Fatalf("workspace did not update one stable message: %s (%v)", frame, err)
	}
}

func TestACPTextPreviewKeepsFirstChunkAndOrderedActivity(t *testing.T) {
	chunk := func(turn, cursor, text string) ConsoleEvent {
		return ConsoleEvent{Kind: "text", Text: text, ACP: &acpprocessor.Activity{
			Source: "live", Kind: "agent_message_chunk", ContentType: "text", TurnID: turn, Cursor: cursor,
		}}
	}
	before := appendConsoleEvents(nil, []ConsoleEvent{chunk("first", "", "first")})
	current := before
	for range consoleEventWindow + 10 {
		current = appendConsoleEvents(current, []ConsoleEvent{chunk("first", "", " more")})
	}
	if before[0].Text != "first" || len(current) != 1 || current[0].Sequence != before[0].Sequence ||
		current[0].Text != "first"+strings.Repeat(" more", consoleEventWindow+10) {
		t.Fatalf("reply did not grow under the original sequence: before=%+v after=%+v", before, current)
	}
	current = appendConsoleEvents(current, []ConsoleEvent{
		{Kind: "tool_call", ToolID: "read"},
		chunk("first", "archived", " with source"),
		chunk("first", "", " after source"),
		chunk("second", "", " new turn"),
		chunk("second", "", strings.Repeat("x", 16<<10)),
	})
	if len(current) != 6 || current[1].Kind != "tool_call" || current[2].ACP.Cursor != "archived" ||
		current[3].Text != " after source" || current[4].Text != " new turn" || current[5].Sequence != 6 {
		t.Fatalf("reply accumulation crossed an event, turn, or segment boundary: %d records", len(current))
	}
}

func TestAddressedTextPreviewKeepsFirstSequenceThroughReconciliation(t *testing.T) {
	event := func(op, text string) []ConsoleEvent {
		return []ConsoleEvent{{Kind: "text", TextID: "legacy-block", TextOp: op, Text: text}}
	}
	first := appendConsoleEvents(nil, event("append", "First draft"))
	current := first
	for range consoleEventWindow + 10 {
		current = appendConsoleEvents(current, event("append", "."))
	}
	if len(current) != 1 || current[0].Text != "First draft"+strings.Repeat(".", consoleEventWindow+10) {
		t.Fatalf("addressed draft lost its beginning: %+v", current)
	}
	current = appendConsoleEvents(current, event("replace", "Corrected."))
	messages := aguiMessages("worker", current)
	if len(messages) != 1 || messages[0].ID != "worker:1" || *messages[0].Content != "Corrected." ||
		first[0].Text != "First draft" {
		t.Fatalf("final reconciliation changed the row or mutated an earlier snapshot: %+v", messages)
	}
}
