package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	pluginapi "agentcommander/plugin-api"
)

func TestPluginIndexThroughAgentctl(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("builds agentctl and runs it as a subprocess")
	}
	work := t.TempDir()
	binary := filepath.Join(work, "agentctl")
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build agentctl: %v\n%s", err, output)
	}
	source := filepath.Join(work, "index.json")
	const fixture = `{"schema":1,"plugins":[{"id":"acme.demo","repository":"acme/demo","name":"Demo"}]}`
	if err := os.WriteFile(source, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(work, "uninitialized-state")
	cmd := exec.CommandContext(t.Context(), binary, "plugin", "index", source)
	cmd.Env = append(os.Environ(), "AGENT_COMMANDER_HOME="+state, "AGENT_COMMANDER_SOCKET="+filepath.Join(state, "service.sock"))
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var index pluginapi.PluginIndex
	if err := json.Unmarshal(raw, &index); err != nil || index.Schema != 1 ||
		len(index.Plugins) != 1 || index.Plugins[0].Repository != "acme/demo" {
		t.Fatalf("agentctl output = %s, parse error %v", raw, err)
	}
	if _, err := os.Stat(state); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read touched Commander state: %v", err)
	}
}
