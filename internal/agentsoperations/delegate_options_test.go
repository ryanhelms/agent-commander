package agentsoperations

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestDelegateOptionsFollowDescriptor(t *testing.T) {
	got, err := DelegateOptions(DelegateDescriptor())
	want := []DelegateOption{{Field: "client", Name: "client"}, {Field: "host", Name: "host"}, {Field: "idempotency_key", Name: "idempotency-key"}, {Field: "kind", Name: "kind"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("options: %+v (%v)", got, err)
	}
	for _, change := range []struct {
		name  string
		apply func(map[string]any, map[string]any)
	}{
		{"removed field", func(_ map[string]any, p map[string]any) { delete(p, "host") }},
		{"new unsupported field", func(_ map[string]any, p map[string]any) { p["new_option"] = map[string]any{"type": "string"} }},
		{"changed type", func(_ map[string]any, p map[string]any) { p["host"] = map[string]any{"type": "integer"} }},
		{"new default", func(_ map[string]any, p map[string]any) {
			p["host"] = map[string]any{"type": "string", "default": "localhost"}
		}},
		{"changed requiredness", func(input map[string]any, _ map[string]any) {
			input["required"] = []string{"run_id", "name", "task", "host"}
		}},
	} {
		t.Run(change.name, func(t *testing.T) {
			var op map[string]any
			if err := json.Unmarshal(DelegateDescriptor(), &op); err != nil {
				t.Fatal(err)
			}
			input := op["input_schema"].(map[string]any)
			change.apply(input, input["properties"].(map[string]any))
			raw, err := json.Marshal(op)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DelegateOptions(raw); err == nil {
				t.Fatal("accepted incompatible descriptor")
			}
		})
	}
}

func TestDelegateOptionsRejectAddedInputAndDescriptorField(t *testing.T) {
	// Model a future change which adds the same field to both sources but does
	// not add a CLI population/forwarding implementation.
	type extendedInput struct {
		Name   string `json:"name"`
		Task   string `json:"task"`
		Client string `json:"client"`
		Host   string `json:"host"`
		Kind   string `json:"kind"`
		Key    string `json:"idempotency_key"`
		Extra  string `json:"new_option"`
	}
	var op map[string]any
	if err := json.Unmarshal(DelegateDescriptor(), &op); err != nil {
		t.Fatal(err)
	}
	input := op["input_schema"].(map[string]any)
	input["properties"].(map[string]any)["new_option"] = map[string]any{"type": "string"}
	raw, err := json.Marshal(op)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := delegateOptionsForInput(raw, reflect.TypeOf(extendedInput{})); err == nil {
		t.Fatal("accepted input and descriptor field without a CLI mapping")
	}
}
