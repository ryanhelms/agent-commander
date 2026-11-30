package service

import "testing"

func TestNativeFormToolNameSurvivesLaterTitles(t *testing.T) {
	events := []ConsoleEvent{
		{Kind: "tool_call", ToolID: "plan-call", Name: "Approve Plan"},
		{Kind: "tool_update", ToolID: "plan-call", Name: "ExitPlanMode"},
		{Kind: "tool_update", ToolID: "plan-call", Name: "Review the plan"},
		{Kind: "tool_call", ToolID: "unrelated-call", Name: "Initial label"},
		{Kind: "tool_update", ToolID: "unrelated-call", Name: "Updated label"},
	}
	messages := aguiMessages("worker", events)
	if len(messages) != 2 || len(messages[0].ToolCalls) != 1 || len(messages[1].ToolCalls) != 1 ||
		messages[0].ToolCalls[0].Function.Name != "ExitPlanMode" ||
		messages[1].ToolCalls[0].Function.Name != "Updated label" {
		t.Fatalf("tool names were not preserved by exact call: %+v", messages)
	}
	detail := mergeToolDetail(
		ToolDetail{Kind: "tool", Name: "ExitPlanMode", Input: `{"plan":"Verify the exact plan"}`},
		ToolDetail{Kind: "tool", Name: "Review the plan", Result: "Completed"},
	)
	if detail.Name != "ExitPlanMode" || detail.Input != `{"plan":"Verify the exact plan"}` || detail.Result != "Completed" {
		t.Fatalf("later progress replaced the retained plan identity: %+v", detail)
	}
}
