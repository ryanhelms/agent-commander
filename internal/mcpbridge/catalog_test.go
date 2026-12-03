package mcpbridge

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

// checkDelegateSchema compares the advertised fields, types and requiredness.
// The service and CLI use separate contracts, so this is not a parity check.
func checkDelegateSchema(raw json.RawMessage) error {
	var schema struct {
		Type       string `json:"type"`
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		return err
	}
	want := []string{"name", "task", "client", "host", "kind", "idempotency_key"}
	if schema.Type != "object" || len(schema.Properties) != len(want) {
		return fmt.Errorf("unexpected delegate schema: %s", raw)
	}
	for _, name := range want {
		if property, ok := schema.Properties[name]; !ok || property.Type != "string" {
			return fmt.Errorf("missing string field %q", name)
		}
	}
	slices.Sort(schema.Required)
	if !slices.Equal(schema.Required, []string{"name", "task"}) {
		return fmt.Errorf("unexpected required fields %v", schema.Required)
	}
	return nil
}

func TestToolDescriptorsDiscoverSchemasAndRoles(t *testing.T) {
	descriptors, err := ToolDescriptors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(descriptors) == 0 {
		t.Fatal("empty MCP descriptor catalog")
	}
	var delegate, coordinatorOnly *ToolDescriptor
	for i := range descriptors {
		if descriptors[i].Name == "commander_delegate" {
			delegate = &descriptors[i]
		}
		if descriptors[i].Name == "commander_list_tools" {
			coordinatorOnly = &descriptors[i]
		}
	}
	if delegate == nil || !slices.Equal(delegate.Roles, []string{"coordinator", "worker"}) {
		t.Fatalf("delegate roles: %+v", delegate)
	}
	if err := checkDelegateSchema(delegate.InputSchema); err != nil {
		t.Fatal(err)
	}
	if coordinatorOnly == nil || !slices.Equal(coordinatorOnly.Roles, []string{"coordinator"}) {
		t.Fatalf("coordinator-only roles: %+v", coordinatorOnly)
	}
	for _, role := range []string{"coordinator", "worker"} {
		names, err := ToolNames(t.Context(), role)
		if err != nil {
			t.Fatal(err)
		}
		var fromDescriptors []string
		for _, descriptor := range descriptors {
			if slices.Contains(descriptor.Roles, role) {
				fromDescriptors = append(fromDescriptors, descriptor.Name)
			}
		}
		slices.Sort(names)
		slices.Sort(fromDescriptors)
		if !slices.Equal(names, fromDescriptors) {
			t.Fatalf("%s names %v do not match descriptors %v", role, names, fromDescriptors)
		}
	}
}

func TestDelegateSchemaCheckRejectsMissingOption(t *testing.T) {
	descriptors, err := ToolDescriptors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, descriptor := range descriptors {
		if descriptor.Name != "commander_delegate" {
			continue
		}
		var schema map[string]any
		if err := json.Unmarshal(descriptor.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		properties, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Fatalf("no properties in %s", descriptor.InputSchema)
		}
		delete(properties, "host")
		changed, err := json.Marshal(schema)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkDelegateSchema(changed); err == nil {
			t.Fatal("delegate schema with a missing host option passed")
		}
		return
	}
	t.Fatal("delegate tool was not discovered")
}
