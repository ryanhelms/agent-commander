package provider

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"agentcommander/internal/service"
)

func claudeDelta(parent string, index int, text string) string {
	return `{"type":"stream_event","session_id":"s","parent_tool_use_id":"` + parent + `","event":{"type":"content_block_delta","index":` +
		strconv.Itoa(index) + `,"delta":{"type":"text_delta","text":"` + text + `"}}}`
}

func claudeMessageStart(id string) string {
	return `{"type":"stream_event","session_id":"s","event":{"type":"message_start","message":{"id":"` + id + `"}}}`
}

const claudeMessageStop = `{"type":"stream_event","session_id":"s","event":{"type":"message_stop"}}`

func claudeEnvelope(id, content string) string {
	return `{"type":"assistant","session_id":"s","message":{"id":"` + id + `","content":[` + content + `]}}`
}

// renderBatches renders a stream and takes the pending structured events as
// one delivered batch before each frame, the way the runner's flush would.
func renderBatches(t *testing.T, frames ...string) (*screen, [][]service.ConsoleEvent, []string) {
	t.Helper()
	s := &screen{}
	var batches [][]service.ConsoleEvent
	var terminal []string
	err := render(strings.NewReader(strings.Join(frames, "\n")), s, func(streamEvent) error {
		batches = append(batches, s.events)
		terminal = append(terminal, string(s.pending))
		s.events = nil
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	batches = append(batches, s.events)
	terminal = append(terminal, string(s.pending))
	return s, batches, terminal
}

// renderAll keeps every event pending, so updates to one block fold together.
func renderAll(t *testing.T, frames ...string) *screen {
	t.Helper()
	s := &screen{}
	if err := render(strings.NewReader(strings.Join(frames, "\n")), s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestClaudeCommandIncludesPartialMessages(t *testing.T) {
	cmd, err := agentCommand(t.Context(), job{Claude: "claude"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Close() })
	output := slices.Index(cmd.Arguments(), "--output-format")
	if output < 0 || cmd.Arguments()[output+1] != "stream-json" || !slices.Contains(cmd.Arguments(), "--include-partial-messages") {
		t.Fatalf("legacy Claude command does not stream partial messages: %q", cmd.Arguments())
	}
}

func TestClaudePartialTextIsVisibleBeforeFinalAndCorrected(t *testing.T) {
	_, batches, terminal := renderBatches(t,
		claudeMessageStart("msg_1"),
		claudeDelta("", 0, "Hello "),
		claudeDelta("", 0, "wrld"),
		claudeEnvelope("msg_1", `{"type":"text","text":"Hello world."}`),
		claudeMessageStop,
		`{"type":"result","subtype":"success","result":"Hello world."}`,
	)
	// batches[i] holds what frame i-1 published.
	first, second, final := batches[2], batches[3], batches[4]
	if len(first) != 1 || first[0].Text != "Hello " || first[0].TextOp != "replace" || first[0].TextID == "" ||
		len(second) != 1 || second[0].Text != "Hello wrld" || second[0].TextID != first[0].TextID {
		t.Fatalf("partial text was not published under one address before the envelope: %+v %+v", first, second)
	}
	if terminal[3] != "" {
		t.Fatalf("partial text reached the terminal before the envelope: %q", terminal[3])
	}
	if len(final) != 1 || final[0].Text != "Hello world." || final[0].TextID != first[0].TextID || final[0].TextOp != "replace" {
		t.Fatalf("final envelope did not correct the same row: %+v", final)
	}
	if got := terminal[len(terminal)-1]; got != "Hello world.\n" {
		t.Fatalf("terminal did not print the exact final text once: %q", got)
	}
	for _, batch := range batches[5:] {
		if len(batch) != 0 {
			t.Fatalf("result or stop repeated shown text: %+v", batch)
		}
	}
}

func TestClaudePartialTextKeepsOrderAcrossToolsAndMessages(t *testing.T) {
	s := renderAll(t,
		claudeMessageStart("msg_1"),
		claudeDelta("", 0, "First."),
		claudeEnvelope("msg_1", `{"type":"text","text":"First."}`),
		claudeEnvelope("msg_1", `{"type":"tool_use","id":"read","name":"Read","input":{"file_path":"a.go"}}`),
		// A text block after the tool call in the same message stays pending.
		claudeDelta("", 2, "Then."),
		claudeEnvelope("msg_1", `{"type":"text","text":"Then."}`),
		claudeMessageStop,
		`{"type":"user","session_id":"s","message":{"content":[{"type":"tool_result","tool_use_id":"read","content":"package a"}]}}`,
		claudeMessageStart("msg_2"),
		claudeDelta("", 0, "Second."),
		// A late envelope after the stop updates the printed block without printing it again.
		claudeMessageStop,
		claudeEnvelope("msg_2", `{"type":"text","text":"Second."}`),
		`{"type":"result","subtype":"success","result":"Second."}`,
	)
	var texts []service.ConsoleEvent
	var kinds []string
	for _, event := range s.events {
		kinds = append(kinds, event.Kind)
		if event.Kind == "text" {
			texts = append(texts, event)
		}
	}
	if !slices.Equal(kinds, []string{"text", "tool_call", "text", "tool_result", "text"}) {
		t.Fatalf("events are out of order: %q", kinds)
	}
	if texts[0].Text != "First." || texts[1].Text != "Then." || texts[2].Text != "Second." ||
		texts[0].TextID == texts[1].TextID || texts[1].TextID == texts[2].TextID || texts[0].TextID == texts[2].TextID {
		t.Fatalf("text blocks lost their distinct addresses: %+v", texts)
	}
	got := string(s.pending)
	for _, text := range []string{"First.", "Then.", "Second."} {
		if strings.Count(got, text) != 1 {
			t.Fatalf("terminal printed %q %d times: %q", text, strings.Count(got, text), got)
		}
	}
	if !(strings.Index(got, "First.") < strings.Index(got, "→ Read") && strings.Index(got, "→ Read") < strings.Index(got, "Then.") &&
		strings.Index(got, "Then.") < strings.Index(got, "Second.")) {
		t.Fatalf("terminal order changed: %q", got)
	}
}

func TestClaudeUnmatchedPartialKeepsItsRowAtTheNextMessage(t *testing.T) {
	s := renderAll(t,
		claudeMessageStart("msg_a"),
		claudeDelta("", 0, "Lost."),
		claudeMessageStart("msg_b"),
		claudeDelta("", 0, "Kept."),
		claudeEnvelope("msg_b", `{"type":"text","text":"Kept."}`),
		`{"type":"result","subtype":"success","result":"Kept."}`,
	)
	if got := string(s.pending); got != "Lost.\nKept.\n" {
		t.Fatalf("unexpected terminal output: %q", got)
	}
	if len(s.events) != 2 || s.events[0].Text != "Lost." || s.events[1].Text != "Kept." ||
		s.events[0].TextID == "" || s.events[0].TextID == s.events[1].TextID {
		t.Fatalf("unmatched partial lost its row or shared the next message's address: %+v", s.events)
	}
}

func TestClaudePartialTextScopesReusedMessageIDs(t *testing.T) {
	child := func(frame string) string {
		return strings.Replace(frame, `"session_id":"s"`, `"session_id":"s","parent_tool_use_id":"child"`, 1)
	}
	s := renderAll(t,
		claudeMessageStart("msg"), claudeDelta("", 0, "Parent."),
		child(claudeMessageStart("msg")), claudeDelta("child", 0, "Child."),
		claudeEnvelope("msg", `{"type":"text","text":"Parent."}`),
		child(claudeEnvelope("msg", `{"type":"text","text":"Child."}`)),
		`{"type":"result","subtype":"success","result":"Child."}`,
	)
	if len(s.events) != 2 || s.events[0].Text != "Parent." || s.events[1].Text != "Child." ||
		s.events[0].TextID == s.events[1].TextID {
		t.Fatalf("two session message scopes collided: %+v", s.events)
	}
}

func TestClaudeResultRepeatingShownTextIsNotDuplicated(t *testing.T) {
	s := renderAll(t,
		claudeMessageStart("msg_1"),
		claudeDelta("", 0, "Part one."),
		claudeDelta("", 1, "Part two."),
		claudeEnvelope("msg_1", `{"type":"text","text":"Part one."},{"type":"text","text":"Part two."}`),
		claudeMessageStop,
		`{"type":"result","subtype":"success","result":"Part one.\n\nPart two."}`,
	)
	if got := string(s.pending); got != "Part one.\nPart two.\n" || len(s.events) != 2 {
		t.Fatalf("result repeated shown text: %q %+v", got, s.events)
	}
	s = renderAll(t,
		claudeEnvelope("msg_1", `{"type":"text","text":"Shown."}`),
		`{"type":"result","subtype":"success","result":"A different summary."}`,
	)
	if got := string(s.pending); got != "Shown.\nA different summary.\n" {
		t.Fatalf("a distinct result was dropped: %q", got)
	}
	// The final text came before a tool call and the turn added no more text.
	s = renderAll(t,
		claudeEnvelope("msg_1", `{"type":"text","text":"Done."},{"type":"tool_use","id":"read","name":"Read","input":{}}`),
		`{"type":"user","session_id":"s","message":{"content":[{"type":"tool_result","tool_use_id":"read","content":"ok"}]}}`,
		`{"type":"result","subtype":"success","result":"Done."}`,
	)
	if got := string(s.pending); strings.Count(got, "Done.") != 1 {
		t.Fatalf("result repeated text shown before a tool call: %q", got)
	}
}

func TestClaudeTextUpdatesCoalesceWithinOneBatch(t *testing.T) {
	s := &screen{}
	s.recordEvent(service.ConsoleEvent{Kind: "text", Text: "a", TextID: "x", TextOp: "replace"})
	s.recordEvent(service.ConsoleEvent{Kind: "tool_call", ToolID: "t", Name: "Read"})
	s.recordEvent(service.ConsoleEvent{Kind: "text", Text: "abc", TextID: "x", TextOp: "replace"})
	if len(s.events) != 2 || s.events[0].Text != "abc" || s.eventBytes != len("abc")+len("x")+len("t")+len("Read") {
		t.Fatalf("pending replacement was not folded in place: %+v (%d bytes)", s.events, s.eventBytes)
	}
}
