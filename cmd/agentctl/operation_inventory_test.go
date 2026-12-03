package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentcommander/internal/mcpbridge"
	"agentcommander/internal/service"
)

// This snapshot makes incomplete coverage visible. It is not a parity gate:
// CLI parsers are opaque and a checked-in baseline can be edited. A future
// protected-base ratchet and structured parsers are needed for that guarantee.
type operationInventory struct {
	Version    int                   `json:"version"`
	Commands   []inventoryCommand    `json:"commands"`
	Routes     []inventoryRoute      `json:"routes"`
	MCP        []inventoryMCP        `json:"mcp"`
	Bindings   []inventoryBinding    `json:"bindings"`
	Unresolved []inventoryUnresolved `json:"unresolved"`
}

type inventoryCommand struct {
	Name       string          `json:"name"`
	Dispatcher string          `json:"dispatcher"`
	InUsage    bool            `json:"in_usage"`
	Options    []commandOption `json:"options,omitempty"`
}

type inventoryRoute struct {
	Pattern string   `json:"pattern"`
	Classes []string `json:"classes"`
	Worker  string   `json:"worker"`
	Hosted  bool     `json:"hosted"`
}

type inventoryMCP struct {
	Name         string          `json:"name"`
	Roles        []string        `json:"roles"`
	InputSchema  json.RawMessage `json:"input_schema"`
	SchemaHash   string          `json:"schema_sha256"`
	OutputSchema json.RawMessage `json:"output_schema"`
	OutputHash   string          `json:"output_schema_sha256,omitempty"`
}

type inventoryBinding struct {
	Owner     string          `json:"owner"`
	ID        string          `json:"id"`
	Version   int             `json:"version"`
	Route     string          `json:"route"`
	Operation json.RawMessage `json:"operation"`
}

type inventoryUnresolved struct {
	Scope  string `json:"scope"`
	Reason string `json:"reason"`
}

func canonicalSchema(raw json.RawMessage) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var schema any
	if err := decoder.Decode(&schema); err != nil {
		return nil, err
	}
	return json.Marshal(schema)
}

func makeOperationInventory(commands []command, routes []service.Route, tools []mcpbridge.ToolDescriptor, bindings []service.OperationBinding, devices ...service.DeviceOperationBinding) (operationInventory, error) {
	out := operationInventory{Version: 1, Commands: []inventoryCommand{}, Routes: []inventoryRoute{}, MCP: []inventoryMCP{}, Bindings: []inventoryBinding{}, Unresolved: []inventoryUnresolved{}}
	seen := map[string]bool{}
	unique := func(kind, name string) error {
		key := kind + ":" + name
		if name == "" || seen[key] {
			return fmt.Errorf("invalid or duplicate %s %q", kind, name)
		}
		seen[key] = true
		return nil
	}
	for _, cmd := range commands {
		if err := unique("command", cmd.name); err != nil {
			return out, err
		}
		dispatch := "call"
		if cmd.run != nil && cmd.call == nil {
			dispatch = "run"
		} else if cmd.call == nil || cmd.run != nil {
			return out, fmt.Errorf("command %q must have exactly one dispatcher", cmd.name)
		}
		var options []commandOption
		if cmd.options != nil {
			var err error
			options, err = cmd.options()
			if err != nil {
				return out, fmt.Errorf("command %q option discovery: %w", cmd.name, err)
			}
		}
		out.Commands = append(out.Commands, inventoryCommand{Name: cmd.name, Dispatcher: dispatch, InUsage: cmd.usage != "", Options: options})
		out.Unresolved = append(out.Unresolved, inventoryUnresolved{"cli/" + cmd.name, "subcommands and options are opaque"})
	}
	boundRoutes := map[string]bool{}
	for _, binding := range bindings {
		key := fmt.Sprintf("%s@%d", binding.Operation.ID, binding.Operation.Version)
		if err := unique("binding", key); err != nil {
			return out, err
		}
		raw, err := json.Marshal(binding.Operation)
		if err != nil {
			return out, err
		}
		canonical, err := canonicalSchema(raw)
		if err != nil {
			return out, err
		}
		out.Bindings = append(out.Bindings, inventoryBinding{binding.Owner, binding.Operation.ID, binding.Operation.Version, binding.Route, canonical})
		boundRoutes[binding.Route] = true
		out.Unresolved = append(out.Unresolved,
			inventoryUnresolved{"operation/" + key + "/cli", "no verified CLI adapter"},
			inventoryUnresolved{"operation/" + key + "/mcp", "no verified MCP adapter"})
	}
	// Device-client registrations are not service routes. This inventory has
	// no versioned device-binding field yet, so retain explicit unresolved scopes.
	for _, binding := range devices {
		key := fmt.Sprintf("%s@%d", binding.Operation.ID, binding.Operation.Version)
		if err := unique("device binding", key); err != nil {
			return out, err
		}
		out.Unresolved = append(out.Unresolved,
			inventoryUnresolved{"operation/" + key + "/device", "device-client binding is not represented in the inventory"},
			inventoryUnresolved{"operation/" + key + "/cli", "CLI grammar and binding are not fully verified by the inventory"},
			inventoryUnresolved{"operation/" + key + "/mcp", "MCP binding is not verified by the inventory"})
	}
	for _, route := range routes {
		if err := unique("route", route.Pattern); err != nil {
			return out, err
		}
		classes := make([]string, len(route.Classes))
		for i, class := range route.Classes {
			classes[i] = string(class)
		}
		slices.Sort(classes)
		out.Routes = append(out.Routes, inventoryRoute{route.Pattern, classes, string(route.Worker), route.Hosted})
		if !boundRoutes[route.Pattern] {
			out.Unresolved = append(out.Unresolved, inventoryUnresolved{"route/" + route.Pattern, "no verified operation binding"})
		}
	}
	for _, tool := range tools {
		if err := unique("MCP tool", tool.Name); err != nil {
			return out, err
		}
		raw, err := canonicalSchema(tool.InputSchema)
		if err != nil {
			return out, fmt.Errorf("MCP tool %s schema: %w", tool.Name, err)
		}
		hash := sha256.Sum256(raw)
		var output json.RawMessage
		var outputHash string
		if len(tool.OutputSchema) != 0 {
			output, err = canonicalSchema(tool.OutputSchema)
			if err != nil {
				return out, fmt.Errorf("MCP tool %s output schema: %w", tool.Name, err)
			}
			sum := sha256.Sum256(output)
			outputHash = hex.EncodeToString(sum[:])
		}
		roles := slices.Clone(tool.Roles)
		slices.Sort(roles)
		out.MCP = append(out.MCP, inventoryMCP{tool.Name, roles, raw, hex.EncodeToString(hash[:]), output, outputHash})
		for _, role := range roles {
			// No MCP adapter is currently attached to an operation binding.
			out.Unresolved = append(out.Unresolved, inventoryUnresolved{"mcp/" + role + "/" + tool.Name, "no verified operation adapter"})
			if len(output) == 0 {
				out.Unresolved = append(out.Unresolved, inventoryUnresolved{"mcp/" + role + "/" + tool.Name + "/output-schema", "output schema is not advertised"})
			}
		}
	}
	for _, scope := range []inventoryUnresolved{
		{"mcp/constructors-and-modes", "server constructors and client modes are not centrally enumerated"},
		{"mcp/acp-filtered-views", "assignment-filtered ACP tool views are not inventoried"},
		{"dynamic/plugin-generations", "installed plugin tools and routes depend on the admitted generation and grants"},
		{"dynamic/frontend", "frontend tool offerings depend on the active follow-up"},
		{"dynamic/network", "peer resources and actions depend on current remote grants"},
		{"contracts/error-retry-progress", "error, retry and progress behavior is not derived across interfaces"},
	} {
		out.Unresolved = append(out.Unresolved, scope)
	}
	slices.SortFunc(out.Commands, func(a, b inventoryCommand) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(out.Routes, func(a, b inventoryRoute) int { return strings.Compare(a.Pattern, b.Pattern) })
	slices.SortFunc(out.MCP, func(a, b inventoryMCP) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(out.Bindings, func(a, b inventoryBinding) int {
		if c := strings.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		return a.Version - b.Version
	})
	slices.SortFunc(out.Unresolved, func(a, b inventoryUnresolved) int { return strings.Compare(a.Scope, b.Scope) })
	return out, nil
}

type operationInventorySources struct {
	commands []command
	routes   []service.Route
	tools    []mcpbridge.ToolDescriptor
	bindings []service.OperationBinding
	devices  []service.DeviceOperationBinding
}

func collectOperationInventorySources(t *testing.T) operationInventorySources {
	t.Helper()
	handler, err := service.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	bindings, problems := service.OperationBindings(handler)
	if len(problems) != 0 {
		t.Fatalf("operation binding problems: %v", problems)
	}
	devices, deviceProblems := service.DeviceOperationBindings(handler)
	if len(deviceProblems) != 0 {
		t.Fatalf("device operation binding problems: %v", deviceProblems)
	}
	tools, err := mcpbridge.ToolDescriptors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return operationInventorySources{systemCommands(), service.Routes(handler), tools, bindings, devices}
}

func collectOperationInventory(t *testing.T) operationInventory {
	t.Helper()
	sources := collectOperationInventorySources(t)
	inventory, err := makeOperationInventory(sources.commands, sources.routes, sources.tools, sources.bindings, sources.devices...)
	if err != nil {
		t.Fatal(err)
	}
	if len(inventory.Commands) == 0 || len(inventory.Routes) == 0 || len(inventory.MCP) == 0 {
		t.Fatal("inventory source returned no registrations")
	}
	return inventory
}

func inventoryJSON(inventory operationInventory) ([]byte, error) {
	raw, err := json.MarshalIndent(inventory, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func TestOperationInventoryMatchesBaseline(t *testing.T) {
	raw, err := inventoryJSON(collectOperationInventory(t))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "operation-inventory.json")
	if os.Getenv("COMMANDER_UPDATE_OPERATION_INVENTORY") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	expected, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(expected, raw) {
		t.Fatal("registered operation inventory changed; inspect it and regenerate with COMMANDER_UPDATE_OPERATION_INVENTORY=1 go test ./cmd/agentctl -run '^TestOperationInventoryMatchesBaseline$'")
	}
}

func TestOperationInventoryDetectsRegistrationAndSchemaChanges(t *testing.T) {
	sources := collectOperationInventorySources(t)
	baseline, err := makeOperationInventory(sources.commands, sources.routes, sources.tools, sources.bindings, sources.devices...)
	if err != nil {
		t.Fatal(err)
	}
	baselineJSON, err := inventoryJSON(baseline)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources.commands) < 2 || len(sources.routes) < 2 || len(sources.tools) < 2 {
		t.Fatal("inventory fixture is incomplete")
	}
	// Inject changes into the real inputs, then use the production inventory
	// builder. Do not compare a manually maintained list with itself.
	for _, tc := range []struct {
		name   string
		change func(*operationInventorySources)
	}{
		{"command added", func(s *operationInventorySources) {
			s.commands = append(s.commands, command{name: "new-command", call: func([]string) (apiCall, error) { return apiCall{}, nil }})
		}},
		{"command removed", func(s *operationInventorySources) { s.commands = s.commands[1:] }},
		{"route added", func(s *operationInventorySources) {
			s.routes = append(s.routes, service.Route{Pattern: "GET /v1/new", Classes: []service.AuthClass{service.ClassOwner}})
		}},
		{"route removed", func(s *operationInventorySources) { s.routes = s.routes[1:] }},
		{"MCP added", func(s *operationInventorySources) {
			s.tools = append(s.tools, mcpbridge.ToolDescriptor{Name: "new_tool", Roles: []string{"worker"}, InputSchema: json.RawMessage(`{"type":"object"}`)})
		}},
		{"MCP removed", func(s *operationInventorySources) { s.tools = s.tools[1:] }},
		{"MCP schema changed", func(s *operationInventorySources) {
			s.tools[0].InputSchema = json.RawMessage(`{"type":"object","properties":{"new_option":{"type":"string"}}}`)
		}},
		{"MCP output schema added", func(s *operationInventorySources) {
			s.tools[0].OutputSchema = json.RawMessage(`{"type":"object","properties":{"result":{"type":"string"}}}`)
		}},
		{"MCP role changed", func(s *operationInventorySources) { s.tools[0].Roles = []string{"new-role"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := sources
			changed.commands = slices.Clone(sources.commands)
			changed.routes = slices.Clone(sources.routes)
			changed.tools = slices.Clone(sources.tools)
			tc.change(&changed)
			inventory, err := makeOperationInventory(changed.commands, changed.routes, changed.tools, changed.bindings, changed.devices...)
			if err != nil {
				t.Fatal(err)
			}
			actualJSON, err := inventoryJSON(inventory)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Equal(baselineJSON, actualJSON) {
				t.Fatal("registration or schema change was not detected")
			}
		})
	}
}

func TestOperationInventoryCanonicalizesSchemaObjects(t *testing.T) {
	a, err := canonicalSchema(json.RawMessage(`{"type":"object","properties":{"b":{"type":"integer"},"a":{"type":"string"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := canonicalSchema(json.RawMessage(`{ "properties" : {"a":{"type":"string"},"b":{"type":"integer"}},"type":"object" }`))
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("same schema yielded different canonical forms: %s, %s, %v", a, b, err)
	}
}
