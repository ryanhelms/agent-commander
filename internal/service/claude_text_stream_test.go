package service

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"agentcommander/internal/acpprocessor"
)

func streamedText(sequence int, id, op, text string) ConsoleEvent {
	return ConsoleEvent{Sequence: sequence, Kind: "text", Text: text, TextID: id, TextOp: op}
}

func TestClaudeTextStreamValidation(t *testing.T) {
	f := newFixture(t)
	c := f.run()
	path := "/v1/workers/" + c.ID + "/output"
	invalid := []ConsoleEvent{
		{Kind: "text", Text: "x", TextOp: "replace"},
		{Kind: "text", Text: "x", TextID: "a"},
		{Kind: "text", Text: "x", TextID: "a", TextOp: "insert"},
		{Kind: "tool_call", ToolID: "t", Name: "Read", TextID: "a", TextOp: "replace"},
		{Kind: "text", Text: "x", TextID: strings.Repeat("a", 257), TextOp: "replace"},
		{Kind: "text", Text: "x", TextID: "a", TextOp: "replace",
			ACP: &acpprocessor.Activity{Kind: "agent_message_chunk", MessageID: "m", MessageOp: "append"}},
	}
	for _, event := range invalid {
		f.call("POST", path, c.Token, map[string]any{"events": []ConsoleEvent{event}}, 400, "")
	}
	f.call("POST", path, c.Token, map[string]any{"events": []ConsoleEvent{
		{Kind: "text", Text: "Hel", TextID: "claude-text:m:0", TextOp: "replace"},
		{Kind: "text", Text: "lo", TextID: "claude-text:m:0", TextOp: "append"},
	}}, 200, "")
}

func TestWorkspaceProjectionReplacesStreamedTextInPlace(t *testing.T) {
	w := &Worker{ID: "w", Console: []ConsoleEvent{streamedText(1, "a", "replace", "Hel")}}
	p := workspaceProjection{incrementalReaders: 1}
	p.rebuild([]*Run{{ID: "r", Workers: []*Worker{w}}})
	update := func(events ...ConsoleEvent) []byte {
		t.Helper()
		before := p.revision
		w.Console = append(append([]ConsoleEvent(nil), w.Console...), events...)
		p.updateWorker(w, "", events)
		frame, _, err := p.next(before, true)
		if err != nil {
			t.Fatal(err)
		}
		return frame
	}
	update(ConsoleEvent{Sequence: 2, Kind: "tool_call", ToolID: "call", Name: "Read"})
	frame := update(streamedText(3, "a", "replace", "Hello world"))
	if !bytes.Contains(frame, []byte(`"op":"replace","path":"/runs/0/workers/0/messages/0"`)) ||
		!bytes.Contains(frame, []byte(`"content":"Hello world"`)) || bytes.Contains(frame, []byte(`"op":"add"`)) {
		t.Fatalf("streamed text did not replace its original message: %s", frame)
	}
	frame = update(streamedText(4, "a", "append", "!"))
	if !bytes.Contains(frame, []byte(`"content":"Hello world!"`)) || bytes.Contains(frame, []byte(`"op":"add"`)) {
		t.Fatalf("appended text did not extend its message: %s", frame)
	}
	// A second block is a separate row after the tool call.
	frame = update(streamedText(5, "b", "replace", "Next"))
	if !bytes.Contains(frame, []byte(`"op":"add","path":"/runs/0/workers/0/messages/-"`)) {
		t.Fatalf("new text block was not added in order: %s", frame)
	}
	messages := p.workers["w"].messages
	if len(messages) != 3 || messages[0].ID != "w:1" || *messages[0].Content != "Hello world!" ||
		messages[0].Metadata != nil || len(messages[1].ToolCalls) != 1 || *messages[2].Content != "Next" {
		t.Fatalf("unexpected projected messages: %+v", messages)
	}
}

func TestWorkspaceProjectionKeepsACPAndStreamAddressesApart(t *testing.T) {
	acp := ConsoleEvent{Sequence: 1, Kind: "text", Text: "acp",
		ACP: &acpprocessor.Activity{Kind: "agent_message_chunk", MessageID: "same", MessageOp: "replace"}}
	messages := aguiMessages("w", []ConsoleEvent{acp, streamedText(2, "same", "replace", "stream")})
	if len(messages) != 2 || *messages[0].Content != "acp" || *messages[1].Content != "stream" ||
		messages[0].Metadata == nil || messages[1].Metadata != nil {
		t.Fatalf("ACP and provider text addresses collided: %+v", messages)
	}
}

func TestOperationConsoleAppliesStreamedTextReplacement(t *testing.T) {
	console := operationConsole{}
	stream := operationMessageStream{}
	events := []ConsoleEvent{{Sequence: 1, Kind: "text", Text: "Before"}, streamedText(2, "a", "replace", "Hel")}
	if _, err := stream.frame(console.project("w", events), true, true); err != nil {
		t.Fatal(err)
	}
	events = append(events, streamedText(3, "a", "replace", "Hello world"))
	wire, err := stream.frame(console.project("w", events), true, true)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot struct {
		Type     string
		Messages []aguiMessage
	}
	if err := json.Unmarshal(bytes.TrimSpace(bytes.TrimPrefix(wire, []byte("data: "))), &snapshot); err != nil {
		t.Fatalf("%v: %s", err, wire)
	}
	if snapshot.Type != "MESSAGES_SNAPSHOT" || len(snapshot.Messages) != 2 || snapshot.Messages[1].ID != "w:2" ||
		*snapshot.Messages[1].Content != "Hello world" {
		t.Fatalf("operation feed did not apply the replacement to the same message: %s", wire)
	}
}
