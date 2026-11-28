package toolregistry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func fixtureTool() Tool {
	return Tool{
		Descriptor: Descriptor{
			ID: "fixture.read", Version: 1, Action: Read, Description: "Fixture.",
			InputSchema: json.RawMessage(`{"type":"object"}`),
		},
		Run: func(context.Context, Scope, map[string]any) (json.RawMessage, error) {
			return json.RawMessage(`{}`), nil
		},
	}
}

func writeGrant(t *testing.T, state, project string, version int, mode os.FileMode) {
	t.Helper()
	body, err := json.Marshal(map[string][]map[string]any{"projects": {{"path": project, "tools": map[string]int{"fixture.read": version}}}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, "tool-grants.json")
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryRequiresPrivateGrantForRegisteredVersion(t *testing.T) {
	project := t.TempDir()
	tool := fixtureTool()
	registry, err := Load(t.TempDir(), tool)
	if err != nil || len(registry.Project(project).Descriptors()) != 0 {
		t.Fatalf("registration alone must grant no access: %v", err)
	}
	for _, test := range []struct {
		name    string
		version int
		mode    os.FileMode
		tools   []Tool
	}{
		{"invalid version", 0, 0600, []Tool{tool}},
		{"duplicate registration", 1, 0600, []Tool{tool, tool}},
		{"public file", 1, 0644, []Tool{tool}},
	} {
		t.Run(test.name, func(t *testing.T) {
			state := t.TempDir()
			writeGrant(t, state, project, test.version, test.mode)
			if _, err := Load(state, test.tools...); err == nil {
				t.Fatal("expected invalid tool configuration to fail closed")
			}
		})
	}
}

func TestUnavailableGrantIsInactiveUntilItsVersionReturns(t *testing.T) {
	state, project, otherProject := t.TempDir(), t.TempDir(), t.TempDir()
	path := filepath.Join(state, "tool-grants.json")
	body := []byte(fmt.Sprintf(`{"projects":[{"path":%q,"tools":{"fixture.read":1,"adag.mqtt.list_topics":{"version":2,"settings":{"topics":["lab/#"]}}}},{"path":%q,"tools":{"adag.mqtt.list_topics":2}}]}`, project, otherProject))
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	mqtt := fixtureTool()
	mqtt.Descriptor.ID, mqtt.Descriptor.Version = "adag.mqtt.list_topics", 2
	handler := mqtt.Run
	mqtt.Run = nil
	mqtt.Bind = func(json.RawMessage) (Handler, error) { return handler, nil }
	olderMQTT := mqtt
	olderMQTT.Descriptor.Version = 1
	for _, phase := range []struct {
		name      string
		tools     []Tool
		available bool
	}{
		{"supported", []Tool{fixtureTool(), mqtt}, true},
		{"missing", []Tool{fixtureTool()}, false},
		{"different version", []Tool{fixtureTool(), olderMQTT}, false},
		{"supported again", []Tool{fixtureTool(), mqtt}, true},
	} {
		t.Run(phase.name, func(t *testing.T) {
			registry, err := Load(state, phase.tools...)
			if err != nil {
				t.Fatal(err)
			}
			_, ok := registry.Project(project).Lookup(mqtt.Descriptor.ID, 2)
			if ok != phase.available {
				t.Fatalf("granted version available = %t, want %t", ok, phase.available)
			}
			if _, ok := registry.Project(project).Lookup(mqtt.Descriptor.ID, 1); ok {
				t.Fatal("an ungranted version inherited access")
			}
			if _, ok := registry.Project(project).Lookup("fixture.read", 1); !ok {
				t.Fatal("an independent tool lost access")
			}
			if _, ok := registry.Project(otherProject).Lookup("fixture.read", 1); ok {
				t.Fatal("another project inherited a scoped grant")
			}
			var want []string
			if !phase.available {
				want = []string{mqtt.Descriptor.ID}
			}
			if got := registry.UnavailableGrants(); !slices.Equal(got, want) {
				t.Fatalf("unavailable grants = %v, want %v", got, want)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, body) {
				t.Fatalf("the configured grant file changed: %v", err)
			}
		})
	}
}

func TestMissingRegistrationCannotHideMalformedGrant(t *testing.T) {
	project := t.TempDir()
	for _, tc := range []struct{ id, grant string }{
		{"invalid id", "1"},
		{"fixture.read", "null"},
		{"fixture.read", "-1"},
		{"fixture.read", `{"version":1,"unsupported":true}`},
	} {
		state := t.TempDir()
		body := fmt.Sprintf(`{"projects":[{"path":%q,"tools":{%q:%s}}]}`, project, tc.id, tc.grant)
		if err := os.WriteFile(filepath.Join(state, "tool-grants.json"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(state); err == nil {
			t.Fatalf("invalid grant %v skipped without an error", tc)
		}
	}
}

func TestGrantStopsMatchingRetargetedProject(t *testing.T) {
	state := t.TempDir()
	original, replacement := t.TempDir(), t.TempDir()
	configured := filepath.Join(t.TempDir(), "checkout")
	if err := os.Symlink(original, configured); err != nil {
		t.Fatal(err)
	}
	writeGrant(t, state, configured, 1, 0600)
	registry, err := Load(state, fixtureTool())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.Project(configured).Lookup("fixture.read", 1); !ok {
		t.Fatal("expected the configured checkout to have a grant")
	}
	next := configured + ".next"
	if err := os.Symlink(replacement, next); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, configured); err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.Project(configured).Lookup("fixture.read", 1); ok {
		t.Fatal("a retargeted checkout inherited the original grant")
	}
}
