package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

func checkFreshClaude(string) error {
	executable, useACP, err := claudeRunner()
	if err != nil {
		return err
	}
	if useACP {
		executable, err = executablePath("claude", "AGENT_COMMANDER_CLAUDE")
		if err != nil {
			return nil // The selected adapter can supply Claude itself.
		}
	}
	return checkClaudeSignIn(executable)
}

// checkClaudeSignIn trusts only conclusive native status. Older CLIs and
// adapters can have usable authentication without reporting it in this format.
func checkClaudeSignIn(executable string) error {
	for _, key := range [...]string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"} {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			// An explicit credential can be used instead of the stored sign-in.
			return nil
		}
	}
	for _, key := range [...]string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" && value != "0" && !strings.EqualFold(value, "false") {
			return nil // The selected provider owns its own authentication.
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "auth", "status", "--json")
	cmd.WaitDelay = 100 * time.Millisecond
	cmd.Env = []string{}
	for _, key := range [...]string{"HOME", "PATH", "TMPDIR", "USER", "LOGNAME", "SHELL", "LANG", "CLAUDE_CONFIG_DIR", "ANTHROPIC_BASE_URL"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	var output claudeAuthOutput
	cmd.Stdout = &output
	err := cmd.Run()
	var exit *exec.ExitError
	if ctx.Err() != nil || output.exceeded || err != nil && !errors.As(err, &exit) {
		return nil
	}
	var status struct {
		LoggedIn  *bool  `json:"loggedIn"`
		ExpiresAt string `json:"loginExpiresAt"`
	}
	if json.Unmarshal(output.buffer.Bytes(), &status) != nil || status.LoggedIn == nil {
		return nil
	}
	if !*status.LoggedIn {
		return errors.New("Claude Code is signed out; sign in before starting a new run")
	}
	if expiry, err := time.Parse(time.RFC3339Nano, status.ExpiresAt); err == nil && !expiry.After(time.Now()) {
		return errors.New("the Claude Code sign-in expired; sign in before starting a new run")
	}
	return nil
}

type claudeAuthOutput struct {
	buffer   bytes.Buffer
	exceeded bool
}

func (b *claudeAuthOutput) Write(p []byte) (int, error) {
	const maxAuthOutput = 64 * 1024
	if len(p) > maxAuthOutput-b.buffer.Len() {
		b.exceeded = true
		return 0, errors.New("Claude status exceeds the probe output limit")
	}
	return b.buffer.Write(p)
}
