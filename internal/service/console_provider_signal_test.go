package service

import "testing"

func TestAGUIProviderSignalPromotesAnAddressedConsoleRow(t *testing.T) {
	partial := ConsoleEvent{Kind: "text", TextID: "block", TextOp: "replace", Text: "Tentative"}
	failure := ConsoleEvent{Kind: "text", TextID: "block", TextOp: "replace", Text: "The request expired.",
		ProviderSignal: ProviderModelAPIError}
	hook := ConsoleEvent{Kind: "output", Text: "Check the status.", ProviderSignal: ProviderHookSystemMessage}
	events := appendConsoleEvents(nil, []ConsoleEvent{partial, failure, hook})
	messages := aguiMessages("worker", events)
	if len(messages) != 2 || messages[0].Role != "system" || messages[0].ID != "worker:1" ||
		messages[0].Metadata == nil || messages[0].Metadata.ProviderSignal != ProviderModelAPIError ||
		messages[0].Content == nil || *messages[0].Content != failure.Text ||
		messages[1].Metadata == nil || messages[1].Metadata.ProviderSignal != ProviderHookSystemMessage {
		t.Fatalf("provider signals changed the original position or lost their type: %+v", messages)
	}
	events = appendConsoleEvents(nil, []ConsoleEvent{partial, {Kind: "output", Text: "Between"}, failure})
	messages = aguiMessages("worker", events)
	if len(messages) != 2 || messages[0].ID != "worker:1" || messages[0].Role != "system" ||
		messages[0].Metadata == nil || messages[0].Metadata.ProviderSignal != ProviderModelAPIError {
		t.Fatalf("late envelope created a duplicate console message: %+v", messages)
	}
}

func TestConsoleProviderSignalRejectsUnsupportedDiscriminators(t *testing.T) {
	for _, event := range []ConsoleEvent{
		{Kind: "output", ProviderSignal: "provider invented this"},
		{Kind: "text", ProviderSignal: ProviderHookSystemMessage},
		{Kind: "tool_call", ToolID: "tool", ProviderSignal: ProviderModelAPIError},
		{Kind: "output", TextID: "block", TextOp: "replace", ProviderSignal: ProviderHookBlocked},
	} {
		if event.validProviderSignal() {
			t.Fatalf("accepted invalid provider signal: %+v", event)
		}
	}
}
