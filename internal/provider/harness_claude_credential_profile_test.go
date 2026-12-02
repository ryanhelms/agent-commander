package provider

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"agent-acp.local/sdks/go/runtime"
	"agentcommander/internal/harness"
	"agentcommander/internal/service"
)

const fixtureStoredClaudeAuth = `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"private-fixture@example.test"}`

func newClaudeCredentialFixture(t *testing.T) (job, runtime.Config) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node unavailable: %v", err)
	}
	home, cwd := t.TempDir(), t.TempDir()
	profile := filepath.Join(home, "alternate profile")
	if err := os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	pkg := t.TempDir()
	adapter := filepath.Join(pkg, "dist", "index.js")
	write := func(name, content string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(pkg, "package.json"), `{"name":"@agentclientprotocol/claude-agent-acp","version":"0.109.1"}`, 0o600)
	write(adapter, `#!/usr/bin/env node
const {realpathSync} = require("node:fs")
if (JSON.stringify(process.argv.slice(2)) !== '["--cli","auth","status","--json"]' ||
    process.cwd() !== realpathSync(process.env.AC_CREDENTIAL_FIXTURE_CWD) ||
    process.env.CLAUDE_CONFIG_DIR !== process.env.AC_CREDENTIAL_FIXTURE_PROFILE) process.exit(2)
process.stderr.write("private fixture auth diagnostic")
process.stdout.write(process.env.AC_CREDENTIAL_FIXTURE_AUTH)
process.exitCode = Number(process.env.AC_CREDENTIAL_FIXTURE_EXIT || 0)
`, 0o700)
	sdk := filepath.Join(pkg, "node_modules", "@anthropic-ai", "claude-agent-sdk")
	write(filepath.Join(sdk, "package.json"), `{"exports":"./index.mjs"}`, 0o600)
	write(filepath.Join(sdk, "index.mjs"), `
import {realpathSync} from "node:fs"
export async function resolveSettings(options) {
  if (options.settingSources.length || process.cwd() !== realpathSync(process.env.AC_CREDENTIAL_FIXTURE_CWD) ||
      process.env.CLAUDE_CONFIG_DIR !== process.env.AC_CREDENTIAL_FIXTURE_PROFILE) throw Error("different adapter environment")
  if (process.env.AC_CREDENTIAL_FIXTURE_POLICY === "override") return {effective:{env:{HOME:"private fixture"}}}
  if (process.env.AC_CREDENTIAL_FIXTURE_POLICY === "unresolved") return {effective:{env:{}},machinePolicy:{didNotLoad:["profile"]}}
  return {effective:{env:{}}}
}
`, 0o600)
	inheritedHome := t.TempDir()
	t.Setenv("HOME", inheritedHome)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(inheritedHome, "wrong profile"))
	t.Setenv("ANTHROPIC_API_KEY", "inherited-fixture-key")
	t.Setenv("CLAUDE_CODE_USE_MANTLE", "1")
	t.Setenv("TMUX_PANE", "%1")
	env := map[string]string{
		"HOME": home, "PATH": filepath.Dir(node) + ":/usr/bin:/bin", "CLAUDE_CONFIG_DIR": profile,
		"AC_CREDENTIAL_FIXTURE_CWD": cwd, "AC_CREDENTIAL_FIXTURE_PROFILE": profile, "AC_CREDENTIAL_FIXTURE_AUTH": fixtureStoredClaudeAuth,
		"ANTHROPIC_API_KEY": "", "ANTHROPIC_AUTH_TOKEN": "", "CLAUDE_CODE_OAUTH_TOKEN": "",
		"ANTHROPIC_BASE_URL": "", "CLAUDE_CODE_USE_BEDROCK": "", "CLAUDE_CODE_USE_VERTEX": "", "CLAUDE_CODE_USE_FOUNDRY": "",
		"CLAUDE_CODE_USE_MANTLE": "", "CLAUDE_CODE_USE_ANTHROPIC_AWS": "", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD": "",
		"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST": "",
	}
	j := job{Worker: service.LaunchSpec{Host: "localhost"}, Adapter: adapter, Harness: "claude"}
	return j, runtime.Config{Command: adapter, WorkingDirectory: cwd, HarnessInstance: service.LocalClaudeHarness, Env: env}
}

func TestClaudeCredentialProfileUsesEffectiveAdapterEnvironment(t *testing.T) {
	j, config := newClaudeCredentialFixture(t)
	scope := j.claudeCredentialBinding(config)
	want := harness.ManagedClaudeProfileID(config.Env["HOME"], config.Env["CLAUDE_CONFIG_DIR"],
		func(key string) string { return config.Env[key] })
	if got := scope.attestProfile(t.Context()); want == "" || got != want {
		t.Fatal("the actual adapter's selected profile was not attested")
	}
	if !scope.confirmsStoredSignIn(t.Context(), want) {
		t.Fatal("the native probe did not confirm the selected stored sign-in")
	}

	// The live session cannot be attributed to a directory substituted
	// after its profile was attested, even at the same spelling.
	profile := config.Env["CLAUDE_CONFIG_DIR"]
	if err := os.Rename(profile, profile+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if scope.confirmsStoredSignIn(t.Context(), want) {
		t.Fatal("a replaced profile received the former profile's binding")
	}
}

func TestClaudeCredentialProfileRejectsAmbiguousProof(t *testing.T) {
	j, config := newClaudeCredentialFixture(t)
	profile := j.claudeCredentialBinding(config).attestProfile(t.Context())
	if profile == "" {
		t.Fatal("could not attest the known fixture profile")
	}
	for _, tc := range []struct{ name, key, value string }{
		{"managed-policy overrides", "AC_CREDENTIAL_FIXTURE_POLICY", "override"},
		{"unresolved managed policy", "AC_CREDENTIAL_FIXTURE_POLICY", "unresolved"},
		{"explicit key", "ANTHROPIC_API_KEY", "fixture-key"},
		{"explicit cloud", "CLAUDE_CODE_USE_BEDROCK", "1"},
		{"Mantle", "CLAUDE_CODE_USE_MANTLE", "1"},
		{"Anthropic AWS", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "1"},
		{"Anthropic Google Cloud", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "1"},
		{"host-managed provider", "CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST", "1"},
		{"custom base URL", "ANTHROPIC_BASE_URL", "https://example.test"},
		{"relative profile", "CLAUDE_CONFIG_DIR", "relative"},
		{"signed out", "AC_CREDENTIAL_FIXTURE_AUTH", `{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`},
		{"OAuth token", "AC_CREDENTIAL_FIXTURE_AUTH", `{"loggedIn":true,"authMethod":"oauth_token","apiProvider":"firstParty"}`},
		{"key source", "AC_CREDENTIAL_FIXTURE_AUTH", `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","apiKeySource":"apiKeyHelper"}`},
		{"external backend", "AC_CREDENTIAL_FIXTURE_AUTH", `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"gateway"}`},
		{"expired", "AC_CREDENTIAL_FIXTURE_AUTH", `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","loginExpiresAt":"2000-01-01T00:00:00Z"}`},
		{"malformed", "AC_CREDENTIAL_FIXTURE_AUTH", "private fixture auth body"},
		{"failed command", "AC_CREDENTIAL_FIXTURE_EXIT", "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := config
			probe.Env = maps.Clone(config.Env)
			probe.Env[tc.key] = tc.value
			candidate := j.claudeCredentialBinding(probe)
			if candidate.confirmsStoredSignIn(t.Context(), profile) {
				t.Fatal("ambiguous or unsuccessful native proof accepted")
			}
		})
	}
}

func TestClaudeCredentialProfileExcludesOtherRunners(t *testing.T) {
	j, config := newClaudeCredentialFixture(t)
	for _, tc := range []struct {
		name   string
		change func(*job)
	}{
		{"Codex", func(j *job) { j.Codex = &managedCodex{} }},
		{"legacy", func(j *job) { j.Adapter = "" }},
		{"remote", func(j *job) { j.Worker.Host = "test-host" }},
		{"SSH", func(j *job) { j.SSH = &sshProfile{} }},
		{"registered or contributed", func(j *job) { j.RegisteredACP = &acpProfile{} }},
		{"built-in", func(j *job) { j.BuiltinInstance = "fixture" }},
		{"focused proof", func(j *job) { j.FocusedProof = true }},
		{"reply only", func(j *job) { j.Worker.ChatReplyOnly = true }},
		{"broker", func(j *job) { j.ACPBroker = &acpBrokerLease{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := j
			tc.change(&candidate)
			if got := candidate.claudeCredentialBinding(config).attestProfile(context.Background()); got != "" {
				t.Fatal("the profile was attributed to a different runner")
			}
		})
	}
}
