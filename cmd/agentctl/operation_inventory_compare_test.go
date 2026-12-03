package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentcommander/internal/operationinventory"
)

func compareOperationInventories(base, candidate []byte) error {
	return operationinventory.CompareLegacy(base, candidate)
}
func rejectDuplicateJSON(raw []byte) error { return operationinventory.ValidateJSON(raw) }
func parseComparableInventory(raw []byte) (struct{}, error) {
	return struct{}{}, operationinventory.ValidateInventory(raw)
}

func TestOperationInventoryComparison(t *testing.T) {
	base, err := os.ReadFile(filepath.Join("testdata", "operation-inventory.json"))
	if err != nil {
		t.Fatal(err)
	}
	var original operationInventory
	if err := json.Unmarshal(base, &original); err != nil {
		t.Fatal(err)
	}
	encode := func(change func(*operationInventory)) []byte {
		t.Helper()
		var clone operationInventory
		if err := json.Unmarshal(base, &clone); err != nil {
			t.Fatal(err)
		}
		change(&clone)
		raw, err := json.Marshal(clone)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	if err := compareOperationInventories(base, base); err != nil {
		t.Fatalf("unchanged inventory: %v", err)
	}
	shrunk := encode(func(i *operationInventory) { i.Unresolved = i.Unresolved[1:] })
	if err := compareOperationInventories(base, shrunk); err != nil {
		t.Fatalf("unchanged registrations with fewer gaps: %v", err)
	}
	reordered := encode(func(i *operationInventory) {
		slices.Reverse(i.Commands)
		slices.Reverse(i.Routes)
		slices.Reverse(i.MCP)
		slices.Reverse(i.Unresolved)
		for n := range i.Routes {
			slices.Reverse(i.Routes[n].Classes)
		}
		for n := range i.MCP {
			slices.Reverse(i.MCP[n].Roles)
		}
	})
	if err := compareOperationInventories(base, reordered); err != nil {
		t.Fatalf("reordering should not change identities: %v", err)
	}
	generated, err := inventoryJSON(collectOperationInventory(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := compareOperationInventories(base, generated); err != nil {
		t.Fatalf("actual registry inventory differs: %v", err)
	}
	// The comparator cannot prove that a removed gap was actually fixed.
	if len(original.Unresolved) == 0 || len(original.Bindings) == 0 {
		t.Fatal("fixture lacks gaps or operation bindings")
	}
	for _, tc := range []struct {
		name   string
		change func(*operationInventory)
	}{
		{"new gap", func(i *operationInventory) {
			i.Unresolved = append(i.Unresolved, inventoryUnresolved{Scope: "new/unresolved", Reason: "missing"})
		}},
		{"changed gap reason", func(i *operationInventory) { i.Unresolved[0].Reason = "different" }},
		{"duplicate gap scope", func(i *operationInventory) {
			i.Unresolved = append(i.Unresolved, inventoryUnresolved{Scope: i.Unresolved[0].Scope, Reason: "different"})
		}},
		{"removed command", func(i *operationInventory) { i.Commands = i.Commands[1:] }},
		{"changed command dispatcher", func(i *operationInventory) {
			if i.Commands[0].Dispatcher == "run" {
				i.Commands[0].Dispatcher = "call"
			} else {
				i.Commands[0].Dispatcher = "run"
			}
		}},
		{"removed route", func(i *operationInventory) {
			for n, r := range i.Routes {
				if r.Pattern != i.Bindings[0].Route {
					i.Routes = append(i.Routes[:n], i.Routes[n+1:]...)
					return
				}
			}
		}},
		{"changed route authorization", func(i *operationInventory) { i.Routes[0].Hosted = !i.Routes[0].Hosted }},
		{"changed route classes", func(i *operationInventory) {
			for n := range i.Routes {
				if i.Routes[n].Worker == "" {
					if slices.Equal(i.Routes[n].Classes, []string{"owner"}) {
						i.Routes[n].Classes = []string{"client"}
					} else {
						i.Routes[n].Classes = []string{"owner"}
					}
					return
				}
			}
		}},
		{"removed tool", func(i *operationInventory) { i.MCP = i.MCP[1:] }},
		{"changed tool role", func(i *operationInventory) { i.MCP[0].Roles = []string{"other"} }},
		{"changed tool schema", func(i *operationInventory) {
			var s map[string]any
			_ = json.Unmarshal(i.MCP[0].InputSchema, &s)
			s["description"] = "changed"
			raw, _ := json.Marshal(s)
			i.MCP[0].InputSchema = raw
			hash := sha256.Sum256(raw)
			i.MCP[0].SchemaHash = hex.EncodeToString(hash[:])
		}},
		{"added tool output schema", func(i *operationInventory) {
			raw := []byte(`{"type":"object"}`)
			i.MCP[0].OutputSchema = raw
			hash := sha256.Sum256(raw)
			i.MCP[0].OutputHash = hex.EncodeToString(hash[:])
		}},
		{"removed binding", func(i *operationInventory) { i.Bindings = []inventoryBinding{} }},
		{"changed operation schema", func(i *operationInventory) {
			var operation map[string]any
			_ = json.Unmarshal(i.Bindings[0].Operation, &operation)
			input := operation["input_schema"].(map[string]any)
			input["description"] = "changed"
			i.Bindings[0].Operation, _ = json.Marshal(operation)
		}},
		{"missing operation authority", func(i *operationInventory) {
			var operation map[string]any
			_ = json.Unmarshal(i.Bindings[0].Operation, &operation)
			delete(operation, "authority")
			i.Bindings[0].Operation, _ = json.Marshal(operation)
		}},
		{"duplicate command", func(i *operationInventory) { i.Commands = append(i.Commands, i.Commands[0]) }},
		{"duplicate binding", func(i *operationInventory) { i.Bindings = append(i.Bindings, i.Bindings[0]) }},
		{"invalid input schema hash", func(i *operationInventory) { i.MCP[0].SchemaHash = strings.Repeat("0", 64) }},
		{"missing binding route", func(i *operationInventory) { i.Bindings[0].Route = "GET /v1/nonexistent" }},
		{"unsupported version", func(i *operationInventory) { i.Version = 2 }},
		{"missing commands", func(i *operationInventory) { i.Commands = nil }},
		{"missing unresolved", func(i *operationInventory) { i.Unresolved = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := encode(tc.change)
			malformed := []string{"duplicate gap scope", "duplicate command", "duplicate binding", "invalid input schema hash", "missing binding route", "unsupported version", "missing commands", "missing unresolved", "missing operation authority"}
			if !slices.Contains(malformed, tc.name) {
				if _, err := parseComparableInventory(candidate); err != nil {
					t.Fatalf("mutation should be valid inventory data: %v", err)
				}
			}
			if err := compareOperationInventories(base, candidate); err == nil {
				t.Fatal("comparison accepted regression or malformed data")
			}
		})
	}
}

func TestInventoryJSONSurrogateValidation(t *testing.T) {
	for _, raw := range []string{`{"x":"\ud83d\ude80"}`, `{"x":"\\ud800"}`, `{"x":"plain"}`} {
		if err := rejectDuplicateJSON([]byte(raw)); err != nil {
			t.Fatalf("valid Unicode rejected: %q: %v", raw, err)
		}
	}
	for _, raw := range []string{`{"x":"\ud800"}`, `{"x":"\udc00"}`, `{"x":"\ud800\u0041"}`} {
		if err := rejectDuplicateJSON([]byte(raw)); err == nil {
			t.Fatalf("invalid surrogate accepted: %q", raw)
		}
	}
}

func TestOperationInventoryComparisonRejectsMalformedJSON(t *testing.T) {
	base, err := os.ReadFile(filepath.Join("testdata", "operation-inventory.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][]byte{
		nil, []byte(`{}`), []byte(`null`), append(append([]byte(nil), base...), []byte(` {}`)...),
		bytes.Replace(base, []byte(`"version": 1`), []byte(`"version": 1, "version": 1`), 1),
		bytes.Replace(base, []byte(`"version": 1`), []byte(`"version": 1, "\u0076ersion": 1`), 1),
		bytes.Replace(base, []byte(`"in_usage": false`), []byte(`"in_usage": null`), 1),
		bytes.Replace(base, []byte(`"version": 1`), []byte(`"version": 1, "unexpected": true`), 1),
		bytes.Replace(base, []byte(`"version": 1`), []byte(`"version": 1, "\ud800": 1`), 1),
		append([]byte(nil), 0xff),
	} {
		if err := compareOperationInventories(invalid, base); err == nil {
			t.Fatal("accepted malformed base")
		}
		if err := compareOperationInventories(base, invalid); err == nil {
			t.Fatal("accepted malformed candidate")
		}
	}
}

func TestOperationInventoryComparisonProtectsDiscoveredOptions(t *testing.T) {
	current := collectOperationInventory(t)
	original, err := inventoryJSON(current)
	if err != nil {
		t.Fatal(err)
	}
	var legacy operationInventory
	if err := json.Unmarshal(original, &legacy); err != nil {
		t.Fatal(err)
	}
	for i := range legacy.Commands {
		legacy.Commands[i].Options = nil
	}
	old, err := inventoryJSON(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := compareOperationInventories(old, original); err != nil {
		t.Fatalf("adding option evidence to old baseline: %v", err)
	}
	if err := compareOperationInventories(original, old); err == nil {
		t.Fatal("removed option evidence accepted")
	}
	for _, change := range []struct {
		name  string
		apply func(*inventoryCommand)
	}{
		{"remove", func(c *inventoryCommand) { c.Options = c.Options[1:] }},
		{"default", func(c *inventoryCommand) { c.Options[0].Default = "different" }},
		{"mapping", func(c *inventoryCommand) { c.Options[0].Field = "other" }},
		{"duplicate", func(c *inventoryCommand) { c.Options = append(c.Options, c.Options[0]) }},
	} {
		t.Run(change.name, func(t *testing.T) {
			var modified operationInventory
			if err := json.Unmarshal(original, &modified); err != nil {
				t.Fatal(err)
			}
			found := false
			for i := range modified.Commands {
				if modified.Commands[i].Name == "delegate" {
					found = true
					change.apply(&modified.Commands[i])
					break
				}
			}
			if !found {
				t.Fatal("delegate missing")
			}
			raw, err := inventoryJSON(modified)
			if err != nil {
				t.Fatal(err)
			}
			if err := compareOperationInventories(original, raw); err == nil {
				t.Fatal("changed existing option accepted")
			}
		})
	}
}
