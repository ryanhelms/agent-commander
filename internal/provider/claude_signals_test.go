package provider

import (
	"strings"
	"testing"
	"unicode/utf8"

	"agentcommander/internal/service"
)

func TestClaudeProviderSignalsUseExplicitLegacyFrames(t *testing.T) {
	s := renderAll(t,
		claudeMessageStart("failed"), claudeDelta("", 0, "Tentative"),
		`{"type":"assistant","session_id":"s","error":"rate_limit","message":{"id":"failed","content":[{"type":"text","text":"The provider is busy. PRIVATE_API_DETAILS"}]}}`,
		`{"type":"assistant","isApiErrorMessage":true,"message":{"content":"Request expired. PRIVATE_API_DETAILS"}}`,
		`{"type":"assistant","isApiErrorMessage":true,"message":{"content":[]}}`,
		`{"type":"assistant","isApiErrorMessage":"true","error":"made_up","message":{"content":"API error in ordinary prose."}}`,
		`{"type":"assistant","message":{"error":"rate_limit","content":"A nested error tag does not identify the frame."}}`,
		`{"type":"system","subtype":"hook_system_message","content":"Check the status.","stdout":"PRIVATE_HOOK_STDOUT"}`,
		`{"type":"attachment","attachment":{"type":"hook_non_blocking_error","content":"A warning.","command":"PRIVATE_COMMAND"}}`,
		`{"type":"attachment","attachment":{"type":"hook_blocking_error","content":"The hook blocked continuation."}}`,
		`{"type":"system","subtype":"hook_response","outcome":"error","output":"PRIVATE_UNKNOWN_HOOK"}`,
		`{"type":"result","subtype":"success"}`,
	)
	want := []struct{ signal, detail string }{
		{service.ProviderModelAPIError, "The provider is busy."},
		{service.ProviderModelAPIError, "Request expired."},
		{service.ProviderModelAPIError, ""},
		{service.ProviderHookSystemMessage, "Check the status."},
		{service.ProviderHookNonBlockingError, "A warning."},
		{service.ProviderHookBlocked, "The hook blocked continuation."},
	}
	var typed []service.ConsoleEvent
	var ordinary []string
	for _, event := range s.events {
		if strings.Contains(event.Text, "PRIVATE_") || event.Text == "Tentative" {
			t.Fatalf("unexpected console content: %+v", event)
		}
		if event.ProviderSignal == "" {
			if event.Kind == "text" {
				ordinary = append(ordinary, event.Text)
			}
			continue
		}
		typed = append(typed, event)
	}
	if len(typed) != len(want) {
		t.Fatalf("unexpected typed events: %+v", typed)
	}
	for i, event := range typed {
		if event.ProviderSignal != want[i].signal || event.Text != want[i].detail {
			t.Errorf("event %d = %+v, want %+v", i, event, want[i])
		}
	}
	if typed[0].TextID == "" || typed[0].TextOp != "replace" {
		t.Errorf("failure lost its streamed block address: %+v", typed[0])
	}
	if len(ordinary) != 2 || strings.Contains(string(s.pending), "PRIVATE_") {
		t.Fatalf("ordinary prose changed or raw details reached the terminal: ordinary=%q terminal=%q", ordinary, s.pending)
	}
}

func TestClaudeProviderSignalReplacesAlreadyPublishedPartial(t *testing.T) {
	_, batches, terminal := renderBatches(t,
		claudeMessageStart("failed"), claudeDelta("", 0, "Tentative"),
		`{"type":"assistant","session_id":"s","isApiErrorMessage":true,"message":{"id":"failed","content":"Request expired. PRIVATE_API_DETAILS"}}`,
		`{"type":"result","subtype":"success","result":"Request expired. PRIVATE_API_DETAILS"}`,
	)
	partial, final := batches[2], batches[3]
	if len(partial) != 1 || len(final) != 1 || partial[0].TextID == "" || partial[0].TextID != final[0].TextID ||
		partial[0].ProviderSignal != "" || final[0].ProviderSignal != service.ProviderModelAPIError || final[0].TextOp != "replace" {
		t.Fatalf("wrong partial or final batch: %+v -> %+v", partial, final)
	}
	for _, event := range batches[4] {
		if event.Kind == "text" {
			t.Fatalf("result republished an API-error payload: %+v", batches[4])
		}
	}
	if strings.Contains(terminal[len(terminal)-1], "PRIVATE_") {
		t.Fatalf("result copied the diagnostic to the terminal: %q", terminal)
	}
}

func TestClaudeEmptyProviderErrorReplacesOnlyMatchingPartial(t *testing.T) {
	const partialText = "Unpublished diagnostic details"
	for _, tc := range []struct {
		name, envelope string
		replaces       bool
	}{
		{"matching error", `{"type":"assistant","session_id":"s","isApiErrorMessage":true,"message":{"id":"failed","content":[]}}`, true},
		{"unrelated error", `{"type":"assistant","session_id":"s","isApiErrorMessage":true,"message":{"id":"unrelated","content":[]}}`, false},
		{"other scope", `{"type":"assistant","session_id":"s","parent_tool_use_id":"child","isApiErrorMessage":true,"message":{"id":"failed","content":[]}}`, false},
		{"ordinary empty envelope", claudeEnvelope("failed", ""), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, batches, terminal := renderBatches(t,
				claudeMessageStart("failed"), claudeDelta("", 0, partialText), tc.envelope,
				`{"type":"result","subtype":"success"}`,
			)
			partial, final := batches[2], batches[3]
			if len(partial) != 1 || partial[0].TextID == "" || partial[0].Text != partialText {
				t.Fatalf("the partial was not published: %+v", partial)
			}
			if tc.replaces {
				if len(final) != 1 || final[0].TextID != partial[0].TextID || final[0].TextOp != "replace" ||
					final[0].ProviderSignal != service.ProviderModelAPIError || final[0].Text != "" {
					t.Fatalf("the empty API error did not replace the same row: %+v", final)
				}
				if len(batches[4]) != 0 {
					t.Fatalf("the result republished discarded text: %+v", batches[4])
				}
			} else if len(final) != 0 && final[0].TextID != "" {
				t.Fatalf("an unrelated or ordinary envelope replaced a partial: %+v", final)
			}
			got := terminal[len(terminal)-1]
			if tc.replaces && got != "" || !tc.replaces && got != partialText+"\n" {
				t.Fatalf("unexpected terminal transcript: %q", got)
			}
		})
	}
}

func TestClaudeProviderSignalPreviewsAreBoundedUTF8(t *testing.T) {
	event, ok := claudeHookSignal([]byte(`{"type":"system","subtype":"hook_system_message","content":"\u001b` +
		strings.Repeat("界", service.MaxProviderSignalBytes) + `"}`))
	if !ok || len(event.Text) > service.MaxProviderSignalBytes || !utf8.ValidString(event.Text) ||
		strings.ContainsRune(event.Text, '\x1b') {
		t.Fatalf("invalid bounded preview: %+v", event)
	}
}

func TestClaudeProviderSignalBoundsWorkerFailureStatus(t *testing.T) {
	const failedResult = `{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["PRIVATE_RESULT_DETAILS"]}`
	for _, tc := range []struct {
		name, assistant, want string
	}{
		{"typed", `{"type":"assistant","error":"authentication_failed","message":{"content":"Sign in again. PRIVATE_API_DETAILS"}}`,
			"Claude reported: Sign in again."},
		{"typed without text", `{"type":"assistant","isApiErrorMessage":true}`, "Claude reported: model API error"},
		{"unrelated turn failure", `{"type":"assistant","message":{"content":"No explicit API error."}}`,
			"Claude reported: PRIVATE_RESULT_DETAILS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &screen{}
			err := render(strings.NewReader(tc.assistant+"\n"+failedResult), s)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("failure = %v, want %q", err, tc.want)
			}
		})
	}
}
