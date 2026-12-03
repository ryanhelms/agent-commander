package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestProtectedDelegateCommand(t *testing.T) {
	command, ok := findCommand("delegate-protected")
	if !ok || command.call == nil {
		t.Fatal("protected command missing")
	}
	call, err := command.call([]string{"delegate-protected", "--client=", "--kind=review", "--idempotency-key=a,b", "run", "parent", "name", "task"})
	want := map[string]string{"parent_id": "parent", "name": "name", "task": "task", "kind": "review", "idempotency_key": "a,b"}
	raw, marshalErr := json.Marshal(call.input)
	var got map[string]string
	decodeErr := json.Unmarshal(raw, &got)
	if err != nil || marshalErr != nil || decodeErr != nil || !call.once || call.path != "/v1/runs/run/delegations-v2" || call.method != "POST" || !reflect.DeepEqual(got, want) {
		t.Fatalf("call=%+v err=%v", call, err)
	}
	for _, args := range [][]string{{"delegate-protected", "run", "parent", " ", "task"}, {"delegate-protected", "--kind=other", "run", "parent", "name", "task"}, {"delegate-protected", "--unknown", "run", "parent", "name", "task"}} {
		if _, err := command.call(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	for i := 1; i < 9; i++ {
		args := []string{"delegate-protected", "--client", "client", "--host", "host", "run", "parent", "name", "task"}
		args[i] = string([]byte{0xff})
		if _, err := command.call(args); err == nil {
			t.Errorf("accepted invalid UTF-8 at %d", i)
		}
	}
	for _, flag := range []string{"--client", "--host", "--kind", "--idempotency-key"} {
		if _, err := command.call([]string{"delegate-protected", flag, string([]byte{0xff}), "run", "parent", "name", "task"}); err == nil {
			t.Errorf("accepted invalid UTF-8 for %s", flag)
		}
	}
	call, err = command.call([]string{"delegate-protected", "run", "parent", "�", "task"})
	raw, marshalErr = json.Marshal(call.input)
	decodeErr = json.Unmarshal(raw, &got)
	if err != nil || marshalErr != nil || decodeErr != nil || got["name"] != "�" {
		t.Fatalf("valid replacement character: %+v %v", call, err)
	}
}
