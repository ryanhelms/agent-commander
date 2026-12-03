package delegategen

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDelegationBootstrapWithoutGeneratedOutput(t *testing.T) {
	root := filepath.Clean("../../..")
	temp := t.TempDir()
	for _, dir := range []string{"multiplayer/hostkit/argumentdigest", "internal/agentsoperations/delegategen", "plugin-api/delegategen"} {
		if err := os.CopyFS(filepath.Join(temp, dir), os.DirFS(filepath.Join(root, dir))); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(temp, "go.mod"), []byte("module agentcommander\n\ngo 1.25.0\n\nrequire agentcommander.network/hostkit v0.0.0\n\nreplace agentcommander.network/hostkit => ./multiplayer/hostkit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(temp, "multiplayer/hostkit/go.mod"), []byte("module agentcommander.network/hostkit\n\ngo 1.25.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(root, Source))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(temp, Source), source, 0644); err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile(filepath.Join(root, Output))
	if err != nil {
		t.Fatal(err)
	}
	generated := filepath.Join(temp, Output)
	if _, err := os.Stat(generated); !os.IsNotExist(err) {
		t.Fatalf("test requires absent output: %v", err)
	}
	run := func() ([]byte, error) {
		cmd := exec.Command("go", "run", "./plugin-api/delegategen", "-repo", temp)
		cmd.Dir = temp
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off")
		return cmd.CombinedOutput()
	}
	if out, err := run(); err != nil {
		t.Fatalf("bootstrap: %v\n%s", err, out)
	}
	actual, err := os.ReadFile(generated)
	if err != nil || !bytes.Equal(actual, expected) {
		t.Fatalf("bootstrap output differs: %v", err)
	}
	var sourceObject map[string]any
	if err := json.Unmarshal(source, &sourceObject); err != nil {
		t.Fatal(err)
	}
	props(sourceObject)["host"].(map[string]any)["default"] = "unexpected"
	invalid, err := json.Marshal(sourceObject)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(temp, Source), invalid, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(generated); err != nil {
		t.Fatal(err)
	}
	if out, err := run(); err == nil {
		t.Fatalf("invalid source accepted: %s", out)
	}
	if _, err := os.Stat(generated); !os.IsNotExist(err) {
		t.Fatalf("invalid source wrote output: %v", err)
	}
}
