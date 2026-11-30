package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/plugins"
	"agentcommander/internal/plugins/releasefixture"
)

// TestPluginReleaseInstallThroughAgentctl runs the built agentctl against a
// fake gh on PATH and fixture releases signed with throwaway keys: a first
// install that waits for consent, an update with the pinned key, an update
// with a new capability that stays staged, a changed key that stops an
// update, and rollback. An update check reports the pinned-key update
// before it is taken, and installs nothing.
func TestPluginReleaseInstallThroughAgentctl(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("builds agentctl and runs it as a subprocess")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	work := t.TempDir()
	binary := filepath.Join(work, "agentctl")
	if output, err := exec.CommandContext(ctx, "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build agentctl: %v\n%s", err, output)
	}
	root, bin, state := t.TempDir(), t.TempDir(), t.TempDir()
	releasefixture.FakeGH(bin, root)
	key := releasefixture.NewKey()
	const repo = "acme/commander-demo"
	publish := func(version string, k releasefixture.Key, network ...string) {
		manifest, _ := json.Marshal(map[string]any{
			"schema": 2, "id": "acme.demo", "version": version, "api": "1", "name": "Demo",
			"capabilities": map[string]any{"network": network},
		})
		releasefixture.Publish(root, releasefixture.Release{
			Repository: repo, Tag: "v" + version, ID: "acme.demo", Version: version, Key: k,
			Archives: map[string]releasefixture.Archive{plugins.PlatformAny: {
				Name: "demo-" + version + ".tar.gz", Bytes: releasefixture.TarGz([]releasefixture.File{{Name: plugins.ManifestName, Body: string(manifest)}}),
			}},
		})
	}
	agentctl := func(fail bool, args ...string) (string, string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, binary, append([]string{"plugin"}, args...)...)
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "AGENT_COMMANDER_HOME="+state, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if (err != nil) != fail {
			t.Fatalf("agentctl plugin %s: err %v\nstdout %s\nstderr %s", strings.Join(args, " "), err, stdout.String(), stderr.String())
		}
		return stdout.String(), stderr.String()
	}
	version := func() string {
		t.Helper()
		records, err := plugins.List(state)
		if err != nil {
			t.Fatal(err)
		}
		if len(records) == 0 {
			return ""
		}
		return records[0].Version
	}

	publish("1.0.0", key, "api.example.com")
	_, stderr := agentctl(false, "install", repo)
	for _, want := range []string{"Nothing from it has run", "new, not trusted yet", key.Fingerprint, "reach the network host api.example.com", "agentctl plugin consent acme.demo --key"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("install output lacks %q:\n%s", want, stderr)
		}
	}
	if version() != "" {
		t.Fatal("a first install must wait for consent")
	}
	agentctl(true, "consent", "acme.demo", "--key", releasefixture.NewKey().Fingerprint)
	agentctl(true, "consent", "acme.demo", "--key", key.Fingerprint, "--digest", "sha256:00")
	agentctl(false, "consent", "acme.demo", "--key", key.Fingerprint)
	if version() != "1.0.0" {
		t.Fatalf("version after consent = %q", version())
	}

	publish("1.1.0", key, "api.example.com")
	if _, stderr := agentctl(false, "updates"); !strings.Contains(stderr, "No update check is recorded") {
		t.Fatalf("updates without --check must not run gh: %s", stderr)
	}
	if _, stderr := agentctl(false, "updates", "--check"); !strings.Contains(stderr, "acme.demo 1.1.0 is available (1.0.0 is installed)") || version() != "1.0.0" {
		t.Fatalf("an update check must report 1.1.0 and install nothing: %s, version %s", stderr, version())
	}
	if stdout, _ := agentctl(false, "updates"); !strings.Contains(stdout, `"status": "available"`) {
		t.Fatalf("the saved check: %s", stdout)
	}
	if _, stderr := agentctl(false, "update", "acme.demo"); !strings.Contains(stderr, "asks for nothing new") || version() != "1.1.0" {
		t.Fatalf("update with the pinned key: %s, version %s", stderr, version())
	}

	publish("2.0.0", key, "api.example.com", "uploads.example.com")
	if _, stderr := agentctl(false, "update", "acme.demo"); !strings.Contains(stderr, "uploads.example.com  (new)") || version() != "1.1.0" {
		t.Fatalf("an update with a new capability must stay staged: %s, version %s", stderr, version())
	}
	stdout, _ := agentctl(false, "staged")
	if !strings.Contains(stdout, `"version": "2.0.0"`) {
		t.Fatalf("staged list: %s", stdout)
	}
	agentctl(false, "discard", "acme.demo")

	publish("3.0.0", releasefixture.NewKey(), "api.example.com")
	if _, stderr := agentctl(true, "update", "acme.demo"); !strings.Contains(stderr, "publisher key of acme.demo changed") || version() != "1.1.0" {
		t.Fatalf("a changed key must stop the update: %s, version %s", stderr, version())
	}

	if _, stderr := agentctl(false, "rollback", "acme.demo"); !strings.Contains(stderr, "back to 1.0.0") || version() != "1.0.0" {
		t.Fatalf("rollback: %s, version %s", stderr, version())
	}
	agentctl(true, "install", "acme/-demo")
}
