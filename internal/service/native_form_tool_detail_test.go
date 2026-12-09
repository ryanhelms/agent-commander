package service

import "testing"

func TestNativeFormToolDetailKeepsExactNameAcrossProgress(t *testing.T) {
	for _, name := range []string{"ExitPlanMode", "AskUserQuestion", "request_user_input"} {
		initial := ToolDetail{Kind: "tool", Key: "call", Name: name, Input: `{"plan":"Verify the exact plan"}`}
		update := ToolDetail{Kind: "tool", Key: "call", Name: "Progress label", Title: "Progress title", Result: "Completed"}
		got := mergeToolDetail(initial, update)
		if got.Name != name || got.Input != initial.Input || got.Title != update.Title || got.Result != update.Result {
			t.Fatalf("progress changed the native identity or evidence: %+v", got)
		}
	}
	initial := ToolDetail{Kind: "tool", Key: "other-call", Name: "Original label"}
	update := ToolDetail{Kind: "tool", Key: "other-call", Name: "Latest label"}
	if got := mergeToolDetail(initial, update); got.Name != update.Name {
		t.Fatalf("ordinary tool name stopped updating: %+v", got)
	}
}
