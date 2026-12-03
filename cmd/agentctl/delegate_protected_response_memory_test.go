package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"agentcommander/internal/agentsoperations"
	"agentcommander/internal/localapi"
)

func TestProtectedDelegateCLIResponseMemory(t *testing.T) {
	command, ok := findCommand(agentsoperations.ProtectedDelegateCLIName)
	if !ok || command.call == nil {
		t.Fatal("protected command missing")
	}
	call, err := command.call([]string{agentsoperations.ProtectedDelegateCLIName, "run", "parent", "name", "task"})
	if err != nil || !call.once || call.validateResponse == nil || call.refusal == nil || *call.refusal != agentsoperations.ProtectedDelegateRefusal() {
		t.Fatalf("protected command does not attach result validator: %v", err)
	}
	for _, raw := range []string{`{}`, `{"id":"sensitive-worker"}`, `{"receipt":"sensitive-receipt"}`, "", "null", "[]", "true", "12", `"worker"`, "{"} {
		result, err := validateCallResponse(call, json.RawMessage(raw), nil)
		if result != nil || err == nil || !strings.Contains(err.Error(), "outcome is unknown") || !strings.Contains(err.Error(), "reconcile before retrying") || strings.Contains(err.Error(), "sensitive") {
			t.Errorf("invalid result %q: %q %v", raw, result, err)
		}
	}
	for _, code := range []int{403, 503} {
		refusal := &localapi.ResponseError{StatusCode: code}
		got, err := validateCallResponse(call, json.RawMessage("[]"), refusal)
		var status *localapi.ResponseError
		if got != nil || err != refusal || !errors.As(err, &status) || status.StatusCode != code {
			t.Fatalf("changed transport refusal: %v", err)
		}
	}
	legacy, ok := findCommand(agentsoperations.DelegateCLIName)
	if !ok || legacy.call == nil {
		t.Fatal("legacy command missing")
	}
	legacyCall, err := legacy.call([]string{agentsoperations.DelegateCLIName, "run", "parent", "name", "task"})
	if err != nil || legacyCall.once || legacyCall.validateResponse != nil || legacyCall.refusal != nil {
		t.Fatalf("legacy call changed: %v", err)
	}
	got, err := validateCallResponse(legacyCall, json.RawMessage("[]"), nil)
	if err != nil || string(got) != "[]" {
		t.Fatalf("legacy response behavior changed: %q %v", got, err)
	}
}
