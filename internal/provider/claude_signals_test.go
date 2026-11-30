package provider

import (
	"strings"
	"testing"

	model "agent-acp.local/sdks/go/model"
	"agentcommander/internal/service"
)

func TestClaudeProviderSignalsUseTypedLegacyFrames(t *testing.T) {
	s := renderAll(t,
		claudeMessageStart("failed"),
		claudeDelta("", 0, "Tentative error"),
		`{"type":"assistant","session_id":"s","error":"rate_limit","message":{"id":"failed","content":[{"type":"text","text":"The provider is busy. Retry later."}]}}`,
		`{"type":"assistant","session_id":"s","isApiErrorMessage":true,"message":{"content":"Request expired. Not shown."}}`,
		`{"type":"assistant","session_id":"s","message":{"content":"The model request failed. hook_blocking_error"}}`,
		`{"type":"system","subtype":"hook_system_message","content":"Check the first line.","stdout":"raw-hook-output"}`,
		`{"type":"attachment","attachment":{"type":"hook_non_blocking_error","content":"A quiet warning."}}`,
		`{"type":"attachment","attachment":{"type":"hook_blocking_error","content":"The hook denied continuation."}}`,
		`{"type":"system","subtype":"hook_response","outcome":"error","output":"Ambiguous failure"}`,
		`{"type":"result","subtype":"success"}`,
	)
	var rows []service.ConsoleEvent
	for _, event := range s.events {
		if event.ProviderSignal != "" {
			rows = append(rows, event)
		}
	}
	want := []struct{ signal, detail string }{
		{service.ProviderModelAPIError, "The provider is busy."},
		{service.ProviderModelAPIError, "Request expired."},
		{service.ProviderHookSystemMessage, "Check the first line."},
		{service.ProviderHookNonBlockingError, "A quiet warning."},
		{service.ProviderHookBlocked, "The hook denied continuation."},
	}
	if len(rows) != len(want) {
		t.Fatalf("unexpected typed rows: %+v", rows)
	}
	for i, row := range rows {
		if row.ProviderSignal != want[i].signal || row.Text != want[i].detail {
			t.Errorf("signal %d = %+v, want %+v", i, row, want[i])
		}
	}
	if rows[0].TextID == "" || rows[0].TextOp != "replace" {
		t.Fatal("API failure lost the original streamed block address")
	}
	for _, event := range s.events {
		if strings.Contains(event.Text, "raw-hook-output") || event.Text == "Tentative error" {
			t.Fatalf("projection included unrendered detail: %+v", event)
		}
	}
}

func TestClaudeProviderSignalsRetainTypedHistorySource(t *testing.T) {
	hook := sourceJournalRecord("claude.journal.attachment", []byte(
		`{"type":"attachment","attachment":{"type":"hook_system_message","content":"Look up the status."}}`))[0]
	hook.Cursor = "hook"
	failure := sourceJournalRecord("claude.journal.assistant", []byte(
		`{"type":"assistant","isApiErrorMessage":true,"message":{"content":"Request failed. Raw detail."}}`))[0]
	failure.Cursor = "failure"
	rows, err := projectConsoleHistory(func(string) (*model.ReadHistoryResponse, error) {
		return &model.ReadHistoryResponse{Observations: []*model.Observation{hook, failure}}, nil
	})
	if err != nil || len(rows) != 2 {
		t.Fatalf("typed history rows %+v: %v", rows, err)
	}
	if rows[0].ProviderSignal != service.ProviderHookSystemMessage || rows[0].ACP == nil || rows[0].ACP.Cursor != "hook" ||
		rows[1].ProviderSignal != service.ProviderModelAPIError || rows[1].ACP == nil || rows[1].ACP.Cursor != "failure" ||
		rows[1].Text != "Request failed." {
		t.Fatalf("typed history source was lost: %+v", rows)
	}
}
