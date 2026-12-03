package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestConsoleProviderSignalValidation(t *testing.T) {
	f := newFixture(t)
	coordinator := f.run()
	worker := f.delegate(coordinator, "worker")
	path := "/v1/workers/" + worker.ID + "/output"
	hook := ConsoleEvent{Kind: "output", Text: "Check the status.", ProviderSignal: ProviderHookSystemMessage}
	for _, event := range []ConsoleEvent{
		{Kind: "output", Text: "Invented", ProviderSignal: "unrecognized"},
		{Kind: "text", Text: "Wrong kind", ProviderSignal: ProviderHookSystemMessage},
		{Kind: "tool_call", ToolID: "tool", ProviderSignal: ProviderModelAPIError},
		{Kind: "output", TextID: "block", TextOp: "replace", ProviderSignal: ProviderHookBlocked},
		{Kind: "text", TextID: "block", TextOp: "append", ProviderSignal: ProviderModelAPIError},
		{Kind: "output", Text: strings.Repeat("x", MaxProviderSignalBytes+1), ProviderSignal: ProviderHookNonBlockingError},
	} {
		raw := f.call("POST", path, worker.Token, workerOutput{Events: []ConsoleEvent{hook, event}}, 400, "")
		if !bytes.Contains(raw, []byte("invalid console provider signal")) {
			t.Fatalf("wrong refusal for %+v: %s", event, raw)
		}
	}
	f.call("POST", path, coordinator.Token, workerOutput{Events: []ConsoleEvent{hook}}, 403, "")
	f.call("POST", path, worker.Token, workerOutput{Events: []ConsoleEvent{
		hook, {Kind: "text", ProviderSignal: ProviderModelAPIError}, {Kind: "output", Text: "ordinary output"},
	}}, 200, "")
	runPath := "/v1/runs/" + coordinator.RunID
	var result aguiRun
	raw := f.call("GET", runPath+"?view=ag-ui", "", nil, 200, "")
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	messages := result.Workers[1].Messages
	if len(messages) != 3 || messages[0].Role != "system" || messages[0].Metadata == nil ||
		messages[0].Metadata.ProviderSignal != ProviderHookSystemMessage || messages[1].Role != "system" ||
		messages[1].Metadata == nil || messages[1].Metadata.ProviderSignal != ProviderModelAPIError ||
		messages[2].Role != "system" || messages[2].Metadata != nil {
		t.Fatalf("wrong projection after refusing invalid batches: %s", raw)
	}
}

func TestProviderSignalReconcilesTheOriginalWorkspaceMessage(t *testing.T) {
	initial := streamedText(1, "block", "replace", "Tentative")
	failure := streamedText(0, "block", "replace", "The request expired.")
	failure.ProviderSignal = ProviderModelAPIError
	for _, adjacent := range []bool{false, true} {
		t.Run(fmt.Sprintf("adjacent=%t", adjacent), func(t *testing.T) {
			events := []ConsoleEvent{initial}
			if !adjacent {
				events = append(events, ConsoleEvent{Sequence: 2, Kind: "output", Text: "Between"})
			}
			worker := &Worker{ID: "w", Console: events}
			projection := workspaceProjection{incrementalReaders: 1}
			projection.rebuild([]*Run{{ID: "r", Workers: []*Worker{worker}}})
			update := func(event ConsoleEvent) []byte {
				t.Helper()
				incoming := []ConsoleEvent{event}
				before := projection.revision
				worker.Console = appendConsoleEvents(worker.Console, incoming)
				projection.updateWorker(worker, "", incoming)
				frame, _, err := projection.next(before, true)
				if err != nil {
					t.Fatal(err)
				}
				return frame
			}
			frame := update(failure)
			if !bytes.Contains(frame, []byte(`"op":"replace","path":"/runs/0/workers/0/messages/0"`)) ||
				!bytes.Contains(frame, []byte(`"providerSignal":"model_api_error"`)) ||
				bytes.Contains(frame, []byte(`"op":"add"`)) {
				t.Fatalf("warning did not replace its original row: %s", frame)
			}
			update(streamedText(0, "block", "append", "UNEXPECTED_APPEND"))
			messages := projection.workers["w"].messages
			if len(messages) != len(events) || messages[0].ID != "w:1" || messages[0].Role != "system" ||
				messages[0].Content == nil || *messages[0].Content != failure.Text {
				t.Fatalf("typed replacement changed position or admitted extra text: %+v", messages)
			}
			update(streamedText(0, "block", "replace", "Ordinary replacement"))
			messages = projection.workers["w"].messages
			if len(messages) != len(events) || messages[0].ID != "w:1" || messages[0].Role != "assistant" ||
				messages[0].Metadata != nil || messages[0].Content == nil || *messages[0].Content != "Ordinary replacement" {
				t.Fatalf("ordinary replacement retained signal metadata: %+v", messages)
			}
		})
	}
}
