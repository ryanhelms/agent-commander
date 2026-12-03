package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestProtectedDelegateCLIBodySizeMemory(t *testing.T) {
	cmd, ok := findCommand("delegate-protected")
	if !ok || cmd.call == nil {
		t.Fatal("protected command missing")
	}
	args := []string{"delegate-protected", "--idempotency-key=a,b", "run", "親<&", "name", "<&é"}
	call, err := cmd.call(args)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(call.input)
	if err != nil {
		t.Fatal(err)
	}
	args[5] += strings.Repeat("x", (1<<20)-len(raw))
	call, err = cmd.call(args)
	if err != nil {
		t.Fatalf("exact limit: %v", err)
	}
	raw, err = json.Marshal(call.input)
	if err != nil || len(raw) != 1<<20 || !call.once || call.path != "/v1/runs/run/delegations-v2" {
		t.Fatalf("boundary call: %d %+v %v", len(raw), call, err)
	}
	args[5] += "x"
	if _, err := cmd.call(args); err == nil || !strings.Contains(err.Error(), "no request sent") {
		t.Fatalf("over limit: %v", err)
	}
	legacy, ok := findCommand("delegate")
	if !ok {
		t.Fatal("legacy command missing")
	}
	old, err := legacy.call([]string{"delegate", "run", "parent", "name", "task"})
	want := map[string]string{"parent_id": "parent", "name": "name", "task": "task"}
	if err != nil || old.once || old.path != "/v1/runs/run/workers" || !reflect.DeepEqual(old.input, want) {
		t.Fatalf("legacy changed: %+v %v", old, err)
	}
}
