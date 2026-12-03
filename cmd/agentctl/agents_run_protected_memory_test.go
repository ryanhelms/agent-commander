package main

import (
	"encoding/json"
	"strings"
	"testing"

	"agentcommander/internal/agentsoperations"
	"agentcommander/internal/localapi"
)

func TestRunProtectedCLIParsingMemory(t *testing.T) {
	cmd, ok := findCommand("run-protected")
	if !ok || cmd.call == nil {
		t.Fatal("protected command missing")
	}
	call, err := cmd.call([]string{"run-protected", "--client=foo", "--idempotency-key=a,b", "../project%", "first", "task"})
	if err != nil || !call.ownerOnly || !call.once || call.path != agentsoperations.ProtectedRunPath || call.method != "POST" || call.refusal == nil || call.validateResponse == nil {
		t.Fatalf("invalid call: %+v %v", call, err)
	}
	body, ok := call.input.(localapi.PreparedJSON)
	if !ok {
		t.Fatal("request is not prepared JSON")
	}
	raw, err := body.MarshalJSON()
	var got map[string]string
	if err != nil || json.Unmarshal(raw, &got) != nil || got["project_id"] != "../project%" || got["task"] != "first task" || got["client"] != "foo" || got["idempotency_key"] != "a,b" {
		t.Fatalf("invalid request %q: %v", raw, err)
	}
	args := []string{"run-protected", "../é<&", "task<&"}
	bounded, err := cmd.call(args)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := bounded.input.(localapi.PreparedJSON).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	args[2] += strings.Repeat("x", (1<<20)-len(encoded))
	bounded, err = cmd.call(args)
	if err != nil {
		t.Fatalf("exact boundary refused: %v", err)
	}
	encoded, err = bounded.input.(localapi.PreparedJSON).MarshalJSON()
	if err != nil || len(encoded) != 1<<20 {
		t.Fatalf("boundary bytes=%d err=%v", len(encoded), err)
	}
	args[2] += "x"
	if _, err = cmd.call(args); err == nil || !strings.Contains(err.Error(), "no request sent") {
		t.Fatalf("over boundary accepted: %v", err)
	}
	for _, args := range [][]string{
		{"run-protected"}, {"run-protected", "id"}, {"run-protected", "id", " "},
		{"run-protected", "--unknown", "id", "task"}, {"run-protected", string([]byte{0xff}), "task"},
		{"run-protected", "id", string([]byte{0xff})}, {"run-protected", "--client", string([]byte{0xff}), "id", "task"},
		{"run-protected", "--idempotency-key", string([]byte{0xff}), "id", "task"},
	} {
		if _, err := cmd.call(args); err == nil {
			t.Fatalf("invalid CLI args accepted: %q", args)
		}
	}
	if _, err := cmd.call([]string{"run-protected", "�", "�"}); err != nil {
		t.Fatalf("valid U+FFFD rejected: %v", err)
	}
	legacy, ok := findCommand("run")
	if !ok || legacy.call == nil || strings.Contains(legacy.usage, "run-protected") {
		t.Fatal("legacy run registration changed")
	}
}
