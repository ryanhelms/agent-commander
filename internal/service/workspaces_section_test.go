package service

import (
	"os"
	"path/filepath"
	"testing"

	"agentcommander/internal/pluginstate"
)

func TestWorkspaceSectionDocumentValidation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "uncreated")
	section, err := pluginstate.Open(dir).Register("commander.workspaces", workspaceSection())
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"format":1,"plugin":"commander.workspaces","section":"commander.workspaces.catalog","version":1,"value":{"personal_workspace":{"id":"ws-1","name":"Personal"},"workspace_roots":{"ws-1":{"mac":"/work"}},"project_roots":{"p-1":{"mac":"app"}}}}`)
	value, version, err := section.ValidateDocument("", raw)
	if err != nil || version != 1 || len(value) == 0 {
		t.Fatalf("workspace document rejected: version %d, %v", version, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("document validation created the plugin store: %v", err)
	}
	invalid := []byte(`{"format":1,"plugin":"commander.workspaces","section":"commander.workspaces.catalog","version":1,"value":{"personal_workspace":{"id":"","name":"Personal"}}}`)
	if _, _, err := section.ValidateDocument("", invalid); err == nil {
		t.Fatal("invalid workspace identity accepted")
	}
}
