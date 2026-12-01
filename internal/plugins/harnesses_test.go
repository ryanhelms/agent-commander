package plugins

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	pluginapi "agentcommander/plugin-api"
)

// installHarnessPlugin installs a schema 2 plugin whose only contribution is
// one harnesses.entries entry with a shell adapter. It has no runtime, so
// install starts nothing.
func installHarnessPlugin(t *testing.T, stateDir, id, harnessID, adapter string) Record {
	t.Helper()
	src := t.TempDir()
	manifest := map[string]any{
		"schema": 2, "id": id, "version": "1.0.0", "api": "1", "name": "Harness fixture",
		"contributes": map[string]any{HarnessPoint: []any{map[string]any{
			"id": harnessID, "name": "Fixture", "binaries": []string{"commander-absent-fixture-cli"},
			"acp": map[string]any{"command": "bin/adapter"},
		}}},
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "plugin.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "bin", "adapter"), []byte(adapter), 0o700); err != nil {
		t.Fatal(err)
	}
	record, err := Install(t.Context(), stateDir, src, InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func TestManifestRejectsHarnessOutsideItsPluginNamespace(t *testing.T) {
	raw := []byte(`{
		"schema":2,"id":"acme.echo","version":"1.0.0","api":"1","name":"Echo",
		"contributes":{"harnesses.entries":[{"id":"other.plugin.agent","name":"Echo","acp":{"command":"bin/adapter"}}]}
	}`)
	_, err := ParseManifest(raw)
	if err == nil || !strings.Contains(err.Error(), `harness id "other.plugin.agent" must start with the plugin id "acme.echo."`) {
		t.Fatalf("ParseManifest = %v", err)
	}
}

func TestHarnessEntriesKeepEachOwnersNamespace(t *testing.T) {
	entry := func(owner, id string, system bool) pluginapi.Contribution {
		return pluginapi.Contribution{Point: HarnessPoint, Owner: owner, OwnerVersion: "1.0.0", System: system,
			Value: json.RawMessage(`{"id":"` + id + `","name":"X","acp":{"command":"bin/a"}}`)}
	}
	snapshot := pluginapi.ContributionSnapshot{Contributions: []pluginapi.Contribution{
		entry("acme.echo", "acme.echo.agent", false),
		// Another owner's namespace, Claude's and Codex's names, and the
		// plugin's own bare ID are refused.
		entry("evil.plugin", "acme.echo.other", false),
		entry("evil.plugin", "claude", false),
		entry("evil.plugin", "codex", false),
		entry("evil.plugin", "evil.plugin", false),
		// Two plugins may both own a prefix; neither gets the ID.
		entry("beta.one", "beta.one.two.agent", false),
		entry("beta.one.two", "beta.one.two.agent", false),
		// A system entry is the system plugin's own and is skipped here.
		entry("commander.harnesses", "commander.harnesses.x", true),
	}}
	entries, problems := HarnessEntries(snapshot)
	if len(entries) != 1 || entries[0].Entry.ID != "acme.echo.agent" || entries[0].Owner != "acme.echo" {
		t.Fatalf("entries = %+v", entries)
	}
	if len(problems["evil.plugin"]) != 4 || len(problems["beta.one"]) != 1 || len(problems["beta.one.two"]) != 1 || len(problems["acme.echo"]) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	for _, id := range []string{"acme.echo.agent", "claude", "codex", "gemini", "acme", "acme.echoes.agent"} {
		err := CheckHarnessID("acme.echo", id)
		if (err == nil) != (id == "acme.echo.agent") {
			t.Errorf("CheckHarnessID(acme.echo, %q) = %v", id, err)
		}
	}
}

func TestFindHarnessRefusesDisabledTamperedAndShared(t *testing.T) {
	state := t.TempDir()
	record := installHarnessPlugin(t, state, "acme.echo", "acme.echo.agent", "#!/bin/sh\n")
	h, err := FindHarness(state, "acme.echo.agent")
	if err != nil || h.Plugin.ID != "acme.echo" || h.Entry.Acp.Command != "bin/adapter" {
		t.Fatalf("FindHarness = %+v, %v", h, err)
	}
	if _, err := FindHarness(state, "acme.echo.other"); !errors.Is(err, ErrNoHarness) {
		t.Fatalf("unknown harness: %v", err)
	}
	path, err := h.AdapterPath(state)
	if err != nil || path != filepath.Join(evalDir(t, record.Dir(state)), "bin", "adapter") {
		t.Fatalf("AdapterPath = %q, %v", path, err)
	}

	if _, err := SetEnabled(state, "acme.echo", false); err != nil {
		t.Fatal(err)
	}
	if _, err := FindHarness(state, "acme.echo.agent"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled plugin: %v", err)
	}
	if _, err := SetEnabled(state, "acme.echo", true); err != nil {
		t.Fatal(err)
	}

	// Two plugins whose IDs nest both own the same harness ID. A plugin's bare
	// ID is never its harness: install refuses it.
	installHarnessPlugin(t, state, "acme.echo.agent", "acme.echo.agent.x", "#!/bin/sh\n")
	if h, err := FindHarness(state, "acme.echo.agent.x"); err != nil || h.Plugin.ID != "acme.echo.agent" {
		t.Fatalf("FindHarness under a nested prefix: %+v %v", h, err)
	}
	installHarnessPlugin(t, state, "acme.echo.agent.x", "acme.echo.agent.x.y", "#!/bin/sh\n")
	installHarnessPlugin(t, state, "acme.echo.agent", "acme.echo.agent.x.y", "#!/bin/sh\n")
	if _, err := FindHarness(state, "acme.echo.agent.x.y"); err == nil || !strings.Contains(err.Error(), "more than one plugin") {
		t.Fatalf("shared harness ID: %v", err)
	}
	for _, id := range []string{"acme.echo.agent", "acme.echo.agent.x"} {
		if _, err := Remove(state, id); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(record.Dir(state), "bin", "adapter"), []byte("#!/bin/sh\necho changed\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := FindHarness(state, "acme.echo.agent"); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("tampered package: %v", err)
	}
}

func evalDir(t *testing.T, dir string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func TestHarnessAdapterMustStayInsideThePackage(t *testing.T) {
	state := t.TempDir()
	record := installHarnessPlugin(t, state, "acme.echo", "acme.echo.agent", "#!/bin/sh\n")
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	h := Harness{Plugin: record}
	for _, command := range []string{"/bin/sh", "../../bin/sh", "..", "bin/missing", "bin"} {
		h.Entry.Acp.Command = command
		if path, err := h.AdapterPath(state); err == nil {
			t.Errorf("adapter %q resolved to %s", command, path)
		}
	}
	if err := os.Symlink(outside, filepath.Join(record.Dir(state), "bin", "link")); err != nil {
		t.Fatal(err)
	}
	h.Entry.Acp.Command = "bin/link"
	if path, err := h.AdapterPath(state); err == nil || !strings.Contains(err.Error(), "leaves the package") {
		t.Fatalf("a link out of the package resolved to %q: %v", path, err)
	}
}

func TestHarnessAdapterEnvironmentIsAPluginsEnvironment(t *testing.T) {
	state := t.TempDir()
	record := installHarnessPlugin(t, state, "acme.echo", "acme.echo.agent", "#!/bin/sh\n")
	// installed.json edited by hand cannot let a reserved name through.
	record.EnvAllow = []string{"FIXTURE_ALLOWED", "AGENT_COMMANDER_TOKEN", "SSH_AUTH_SOCK"}
	env := Harness{Plugin: record}.AdapterEnv(state, []string{
		"PATH=/usr/bin", "HOME=/home/someone", "AGENT_COMMANDER_TOKEN=secret", "AGENT_COMMANDER_SOCKET=/tmp/s",
		"SSH_AUTH_SOCK=/tmp/agent", "ANTHROPIC_API_KEY=x", "FIXTURE_ALLOWED=yes",
	})
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if name == "AGENT_COMMANDER_TOKEN" || name == "AGENT_COMMANDER_SOCKET" || name == "SSH_AUTH_SOCK" || name == "ANTHROPIC_API_KEY" {
			t.Errorf("%s reached the adapter", name)
		}
	}
	for _, want := range []string{"PATH=/usr/bin", "FIXTURE_ALLOWED=yes", "HOME=" + record.DataDir(state), "AGENT_COMMANDER_PLUGIN_ID=acme.echo"} {
		if !slices.Contains(env, want) {
			t.Errorf("adapter environment lacks %s: %v", want, env)
		}
	}
}

const harnessPollForTest = 50 * time.Millisecond

// TestHarnessAdapterProcess is the agentctl plugin-acp process for the test
// below.
func TestHarnessAdapterProcess(t *testing.T) {
	args := os.Getenv("AC_TEST_HARNESS_ADAPTER")
	if args == "" {
		t.Skip("helper process")
	}
	harnessPoll = harnessPollForTest
	parts := strings.Split(args, "|")
	if err := RunHarnessAdapter(context.Background(), parts[0], parts[1], parts[2], parts[3], parts[4]); err != nil {
		os.Stderr.WriteString("adapter stopped: " + err.Error() + "\n")
		os.Exit(3)
	}
	os.Exit(0)
}

func TestHarnessAdapterStopsWhenThePluginIsDisabled(t *testing.T) {
	state := t.TempDir()
	adapter := "#!/bin/sh\nenv > \"$AGENT_COMMANDER_PLUGIN_DATA/env\"\necho ready\nexec cat\n"
	record := installHarnessPlugin(t, state, "acme.echo", "acme.echo.agent", adapter)
	start := func(digest string) (*exec.Cmd, io.Writer, *bufio.Reader, *strings.Builder) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHarnessAdapterProcess$")
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_TOKEN=must-not-leak", "AGENT_COMMANDER_SOCKET=/tmp/must-not-leak",
			"AC_TEST_HARNESS_ADAPTER="+strings.Join([]string{state, record.ID, record.Version, digest, "acme.echo.agent"}, "|"))
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { stdin.Close() })
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		stderr := &strings.Builder{}
		cmd.Stderr = stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return cmd, stdin, bufio.NewReader(stdout), stderr
	}

	// A session bound to another digest is refused before anything starts.
	stale, _, _, staleErr := start("sha256:" + strings.Repeat("0", 64))
	if err := stale.Wait(); err == nil || !strings.Contains(staleErr.String(), "bound to") {
		t.Fatalf("a stale binding started: %v %s", err, staleErr)
	}

	cmd, stdin, out, stderr := start(record.Digest)
	line, err := out.ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("adapter did not start: %q %v %s", line, err, stderr)
	}
	env, err := os.ReadFile(filepath.Join(record.DataDir(state), "env"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(env), "must-not-leak") || !strings.Contains(string(env), "HOME="+record.DataDir(state)) {
		t.Fatalf("adapter environment:\n%s", env)
	}

	// An update leaves the running adapter alone.
	installHarnessPlugin(t, state, "acme.echo", "acme.echo.agent", adapter+"# 1.0.1\n")
	time.Sleep(10 * harnessPollForTest)
	if _, err := stdin.Write([]byte("still here\n")); err != nil {
		t.Fatal(err)
	}
	if line, err := out.ReadString('\n'); err != nil || line != "still here\n" {
		t.Fatalf("the adapter stopped after an update: %q %v %s", line, err, stderr)
	}
	if _, err := SetEnabled(state, record.ID, false); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(stderr.String(), "was disabled") {
			t.Fatalf("adapter exit %v: %s", err, stderr)
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the adapter kept running after its plugin was disabled")
	}
}
