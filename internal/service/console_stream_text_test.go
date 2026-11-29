package service

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"agentcommander/internal/acpprocessor"
)

func TestACPTextPreviewKeepsArchivedChunksAndMarkdownThroughCompletion(t *testing.T) {
	worker := &Worker{ID: "worker", RunID: "run"}
	projection := workspaceProjection{incrementalReaders: 1}
	projection.rebuild([]*Run{{ID: worker.RunID, Workers: []*Worker{worker}}})
	publish := func(events ...ConsoleEvent) {
		worker.Console = appendConsoleEvents(worker.Console, events)
		projection.updateWorker(worker, "", events)
	}
	publish(ConsoleEvent{Kind: "user", Text: "Write Markdown."})
	var exact strings.Builder
	for i := range 3 * consoleEventWindow {
		text := " word"
		if i == 0 {
			text = "## Fog\n\n- First "
		} else if i == 128 {
			text = "\n- Second "
		}
		exact.WriteString(text)
		publish(ConsoleEvent{Kind: "text", Text: text, ACP: &acpprocessor.Activity{
			Source: "live", Cursor: fmt.Sprint(i), Kind: "agent_message_chunk", ContentType: "text",
			TurnID: "turn", MessageID: "provider-message",
		}})
	}
	publish(ConsoleEvent{Kind: "output", Text: "Turn ended."})
	result := projection.workers[worker.ID].messages
	if len(result) != 3*consoleEventWindow+2 || result[0].Role != "user" ||
		result[1].ID != "worker:2" || result[len(result)-1].Role != "system" {
		t.Fatalf("reply displaced its prompt or start after %d events", len(result))
	}
	var shown strings.Builder
	for i, message := range result[1 : len(result)-1] {
		if message.Metadata.ACP.Cursor != fmt.Sprint(i) {
			t.Fatalf("source %d changed to %q", i, message.Metadata.ACP.Cursor)
		}
		shown.WriteString(*message.Content)
	}
	if shown.String() != exact.String() {
		t.Fatal("projected chunks did not preserve the exact Markdown")
	}
}

func TestConsolePreviewStillCountsUnrelatedEventsAndBoundsLongReplies(t *testing.T) {
	unrelated := make([]ConsoleEvent, consoleEventWindow+2)
	for i := range unrelated {
		unrelated[i] = ConsoleEvent{Kind: "output", Text: "Activity"}
	}
	if got := appendConsoleEvents(nil, unrelated); len(got) != consoleEventWindow || got[0].Sequence != 3 {
		t.Fatalf("ordinary preview window changed: %d events", len(got))
	}
	chunk := &acpprocessor.Activity{Source: "live", Cursor: "source", Kind: "agent_message_chunk",
		ContentType: "text", TurnID: "turn", MessageID: "reply"}
	archive := make([]ConsoleEvent, 2300)
	for i := range archive {
		archive[i] = ConsoleEvent{Kind: "text", Text: "x", ACP: chunk}
	}
	if got := appendConsoleEvents(nil, archive); len(got) != 2048 {
		t.Fatalf("sourced preview has %d records, expected the hard cap", len(got))
	}
	for i := range archive {
		archive[i].Text = strings.Repeat("x", 17<<10)
	}
	if got := appendConsoleEvents(nil, archive); len(got) != consoleEventWindow {
		t.Fatalf("large sourced records bypassed the byte cap: %d events", len(got))
	}
}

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
