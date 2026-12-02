package main

import (
	"reflect"
	"testing"
)

// Exercise the command returned by the real registry. Testing delegateCall
// alone would continue to pass if the command were removed from dispatch.
func TestDelegateRegisteredCommandMapsRoute(t *testing.T) {
	command, ok := findCommand("delegate")
	if !ok || command.call == nil || command.run != nil {
		t.Fatal("delegate is not registered as an API command")
	}
	call, err := command.call([]string{"delegate", "run-1", "parent-1", "reviewer", "read source"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"parent_id": "parent-1", "name": "reviewer", "task": "read source"}
	if call.method != "POST" || call.path != "/v1/runs/run-1/workers" || !reflect.DeepEqual(call.input, want) {
		t.Fatalf("delegate command resolved to %+v, want POST /v1/runs/run-1/workers with %v", call, want)
	}
}
