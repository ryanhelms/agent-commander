package provider

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFreshManagedClaudeChecksNativeSignIn(t *testing.T) {
	f := newHarnessFixture(t)
	home := os.Getenv("HOME")
	profile := filepath.Join(home, "configured-claude")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", profile)
	t.Setenv("AGENT_COMMANDER_TOKEN", "fixture-commander-token")
	for _, key := range []string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	} {
		t.Setenv(key, "")
	}
	// Only the explicitly configured native binary returns a conclusive result.
	executable := filepath.Join(f.bin, "configured-claude")
	t.Setenv("AGENT_COMMANDER_CLAUDE", executable)
	writeStatus := func(t *testing.T, output, exit string) {
		t.Helper()
		script := "#!/bin/sh\n" +
			"[ \"$1 $2 $3\" = 'auth status --json' ] || exit 2\n" +
			"[ \"$CLAUDE_CONFIG_DIR\" = \"$HOME/configured-claude\" ] || exit 2\n" +
			"[ -z \"$AGENT_COMMANDER_TOKEN\" ] || exit 2\n" +
			"printf '%s\\n' '" + output + "'\nexit " + exit + "\n"
		if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	const signedOut = "Claude Code is signed out; sign in before starting a new run"
	for _, tc := range []struct {
		name, status, exit, want string
	}{
		{"signed out", `{"loggedIn":false,"email":"private@example.test"}`, "1", signedOut},
		{"expired", `{"loggedIn":true,"loginExpiresAt":"2000-01-01T00:00:00Z"}`, "0", "the Claude Code sign-in expired; sign in before starting a new run"},
		{"signed in", `{"loggedIn":true}`, "0", ""},
		{"unknown format", `{"status":"unsupported"}`, "1", ""},
		{"old CLI", "unknown command", "2", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeStatus(t, tc.status, tc.exit)
			for _, runtime := range []string{"acp", "legacy"} {
				t.Setenv("AGENT_COMMANDER_RUNTIME", runtime)
				id, err := f.l.CheckFreshClient(" Claude Code ", false)
				if id != "claude" || tc.want == "" && err != nil || tc.want != "" && (err == nil || err.Error() != tc.want) {
					t.Fatalf("%s fresh Claude admission = %q, %v; want %q", runtime, id, err, tc.want)
				}
			}
		})
	}

	writeStatus(t, `{"loggedIn":false}`, "1")
	if err := f.l.CheckClient("claude"); err != nil {
		t.Fatalf("status monitor availability check changed: %v", err)
	}
	if _, err := f.l.CheckFreshClient("claude", true); err != nil {
		t.Fatalf("chat-only admission changed: %v", err)
	}
	for _, key := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "fixture-value")
			if _, err := f.l.CheckFreshClient("claude", false); err != nil {
				t.Fatalf("an explicit provider or credential was blocked: %v", err)
			}
		})
	}
	f.l.acpProfiles = map[string]acpProfile{"claude": {Command: filepath.Join(f.acpBin, "claude-agent-acp")}}
	if id, err := f.l.CheckFreshClient("claude", false); id != "" || err != nil {
		t.Fatalf("independent ACP profile acquired the managed auth gate: %q, %v", id, err)
	}
}

func TestFreshManagedClaudeAllowsAdapterWithoutNativeCLI(t *testing.T) {
	f := newHarnessFixture(t)
	t.Setenv("AGENT_COMMANDER_RUNTIME", "acp")
	t.Setenv("AGENT_COMMANDER_CLAUDE", filepath.Join(f.bin, "missing-claude"))
	if id, err := f.l.CheckFreshClient("claude", false); id != "claude" || err != nil {
		t.Fatalf("adapter-only admission = %q, %v", id, err)
	}
}
