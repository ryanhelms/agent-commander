package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const codexAccountFixtureHandshake = `
IFS= read -r line
[ "$line" = '{"id":0,"method":"initialize","params":{"clientInfo":{"name":"agent_commander","version":"1"}}}' ]
printf '%s\n' '{"id":"0","error":{}}' '{"id":0.0,"error":{}}' \
    '{"id":0,"method":"account/chatgptAuthTokens/refresh"}' '{"id":0,"result":{}}'
IFS= read -r line
[ "$line" = '{"method":"initialized"}' ]
IFS= read -r line
[ "$line" = '{"id":1,"method":"account/read","params":{"refreshToken":false}}' ]
printf '%s\n' "$$" > probe.pid
`

func codexAccountFixture(t *testing.T, body string) (executable, profile string) {
	t.Helper()
	executable = filepath.Join(t.TempDir(), "selected codex")
	profile = filepath.Join(t.TempDir(), "private profile")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	// Darwin can canonicalize /var and /tmp when resolving the working directory.
	profile, err := filepath.EvalSymlinks(profile)
	if err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
set -eu
[ "$#" = 3 ]
[ "$1" = app-server ]
[ "$2" = --listen ]
[ "$3" = stdio:// ]
[ "$PWD" = "$CODEX_HOME" ]
[ "$HOME" = "$CODEX_HOME" ]
[ "$PATH" = /opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin ]
[ -z "${OPENAI_API_KEY+x}${CODEX_API_KEY+x}${CODEX_PATH+x}${SSH_AUTH_SOCK+x}${AGENT_COMMANDER_CODEX_PROFILE+x}${NODE_OPTIONS+x}" ]
printf '%s\n' 'synthetic diagnostic on stderr' >&2
` + codexAccountFixtureHandshake + body
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return executable, profile
}

func TestCodexAccountHandshake(t *testing.T) {
	for _, key := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_PATH", "SSH_AUTH_SOCK", "AGENT_COMMANDER_CODEX_PROFILE", "NODE_OPTIONS", "CODEX_HOME"} {
		t.Setenv(key, "synthetic")
	}
	executable, profile := codexAccountFixture(t, `
printf '%s\n' '{"method":"account/updated","params":{"planType":"wrong"}}' \
    '{"id":99,"error":{}}' '{"id":"1","error":{}}' '{"id":1e0,"error":{}}' \
    '{"id":1,"method":"account/chatgptAuthTokens/refresh"}' \
    '{"id":1,"result":{"account":{"type":"chatgpt","email":"owner@example.invalid","planType":"pro","extra":"discarded"}}}'
IFS= read -r unexpected
`)
	env := Env{Home: t.TempDir(), Getenv: func(string) string { return "synthetic" }, SystemDirs: []string{profile}}
	account, plan := queryCodexAccount(context.Background(), env, executable, profile)
	if account != "owner@example.invalid" || plan != "pro" {
		t.Fatalf("account, plan = %q, %q", account, plan)
	}
	assertCodexAccountReaped(t, profile)
}

func TestCodexAccountResponse(t *testing.T) {
	for _, tc := range []struct{ name, body, account, plan string }{
		{"missing-email", `printf '%s\n' '{"id":1,"result":{"account":{"type":"chatgpt","planType":"team"}}}'`, "", "team"},
		{"null-email", `printf '%s\n' '{"id":1,"result":{"account":{"type":"chatgpt","email":null,"planType":"team"}}}'`, "", "team"},
		{"missing-plan", `printf '%s\n' '{"id":1,"result":{"account":{"type":"chatgpt","email":"owner@example.invalid"}}}'`, "owner@example.invalid", ""},
		{"api-key", `printf '%s\n' '{"id":1,"result":{"account":{"type":"apiKey","email":"ignored","planType":"ignored"}}}'`, "", ""},
		{"null-account", `printf '%s\n' '{"id":1,"result":{"account":null}}'`, "", ""},
		{"null-result", `printf '%s\n' '{"id":1,"result":null}'`, "", ""},
		{"malformed-account", `printf '%s\n' '{"id":1,"result":{"account":{"type":"chatgpt","email":42,"planType":"pro"}}}'`, "", ""},
		{"malformed-frame", `printf '%s\n' 'invalid JSON' '{"id":1,"result":{"account":{"type":"chatgpt","planType":"pro"}}}'`, "", ""},
		{"oversize-frame", `printf '%s%65536s\n' '{"id":1,"result":{"account":{"type":"chatgpt","planType":"pro"}}}' ''`, "", ""},
		{"unterminated-frame", `printf '%s' '{"id":1,"result":{"account":{"type":"chatgpt","planType":"pro"}}}'`, "", ""},
		{"error", `printf '%s\n' '{"id":1,"error":{"code":-32601,"message":"synthetic"}}'`, "", ""},
		{"eof", "exit 1", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executable, profile := codexAccountFixture(t, tc.body+"\n")
			account, plan := queryCodexAccount(context.Background(), Env{}, executable, profile)
			if account != tc.account || plan != tc.plan {
				t.Fatalf("account, plan = %q, %q, want %q, %q", account, plan, tc.account, tc.plan)
			}
			assertCodexAccountReaped(t, profile)
		})
	}
}

func TestCodexAccountTimeout(t *testing.T) {
	executable, profile := codexAccountFixture(t, "IFS= read -r unexpected\n")
	start := time.Now()
	account, plan := queryCodexAccount(context.Background(), Env{Timeout: 300 * time.Millisecond}, executable, profile)
	if account != "" || plan != "" {
		t.Fatalf("account, plan = %q, %q on timeout", account, plan)
	}
	if elapsed := time.Since(start); elapsed >= codexAccountTimeout {
		t.Fatalf("shorter caller timeout was ignored, took %s", elapsed)
	}
	assertCodexAccountReaped(t, profile)
}

func TestCodexAccountRequiresExplicitPrivatePaths(t *testing.T) {
	executable, profile := codexAccountFixture(t, "\n")
	home := t.TempDir()
	standard := filepath.Join(home, ".codex")
	if err := os.Symlink(profile, standard); err != nil {
		t.Fatal(err)
	}
	shared := t.TempDir()
	if err := os.Chmod(shared, 0755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ executable, profile string }{
		{"codex", profile},
		{executable, ""},
		{executable, "relative"},
		{executable, profile}, // Same directory as the default profile.
		{executable, shared},
		{executable, filepath.Join(home, "missing")},
	} {
		account, plan := queryCodexAccount(context.Background(), Env{Home: home}, tc.executable, tc.profile)
		if account != "" || plan != "" {
			t.Fatalf("account, plan = %q, %q for rejected inputs", account, plan)
		}
	}
	for _, dir := range []string{profile, shared} {
		if _, err := os.Stat(filepath.Join(dir, "probe.pid")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fixture ran with rejected inputs, stat err = %v", err)
		}
	}
}

func assertCodexAccountReaped(t *testing.T, profile string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(profile, "probe.pid"))
	if err != nil {
		t.Fatalf("fixture did not receive the expected handshake: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid fixture PID %q", raw)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("fixture process %d was not reaped: %v", pid, err)
	}
}
