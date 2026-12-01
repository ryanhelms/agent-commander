package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

type claudeCredentialProbe struct {
	profile   claudeProfile
	state     string
	alternate bool
	changed   bool
}

type claudeProfile struct {
	id, configured string
	mode           os.FileMode
}

// ManagedClaudeProfileID identifies the physical configuration directory and
// the exact selector used by Claude. The selector distinguishes Keychain
// stores when a caller explicitly sets CLAUDE_CONFIG_DIR.
func ManagedClaudeProfileID(home, configured string, getenv func(string) string) string {
	return resolveClaudeProfile(home, configured, getenv).id
}

func observeClaudeProfile(env Env, entry Entry) claudeProfile {
	if entry.ID != "claude" || !entry.Managed {
		return claudeProfile{}
	}
	return resolveClaudeProfile(env.Home, env.claudeConfigDir(entry), env.Getenv)
}

func resolveClaudeProfile(home, configured string, getenv func(string) string) claudeProfile {
	if getenv != nil && !claudeStoredAuth(getenv) {
		return claudeProfile{}
	}
	path := claudeConfigPath(home, configured)
	if path == "" {
		return claudeProfile{}
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return claudeProfile{}
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return claudeProfile{}
	}
	resolved, err := os.Stat(canonical)
	if err != nil || !os.SameFile(info, resolved) {
		return claudeProfile{}
	}
	identity := credentialDirectoryID(info)
	if identity == "" {
		return claudeProfile{}
	}
	digest := sha256.Sum256([]byte("claude\x00" + configured + "\x00" + canonical + "\x00" + identity))
	return claudeProfile{id: hex.EncodeToString(digest[:]), configured: configured, mode: resolved.Mode()}
}

func claudeConfigPath(home, configured string) string {
	if filepath.IsAbs(configured) {
		return configured
	}
	if configured == "" && filepath.IsAbs(home) {
		return filepath.Join(home, ".claude")
	}
	return ""
}

func claudeStoredAuth(getenv func(string) string) bool {
	for _, key := range [...]string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_BASE_URL",
	} {
		if strings.TrimSpace(getenv(key)) != "" {
			return false
		}
	}
	for _, key := range [...]string{
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
		"CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD",
		"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST",
	} {
		if value := strings.TrimSpace(getenv(key)); value != "" && value != "0" && !strings.EqualFold(value, "false") {
			return false
		}
	}
	return true
}

func (probe *claudeCredentialProbe) record(fields map[string]any, auth Auth) {
	if raw, defined := fields["apiProvider"]; defined {
		provider, ok := raw.(string)
		if !ok || provider == "" {
			return
		}
		if provider != "firstParty" {
			probe.alternate = true
			return
		}
	}
	if raw, defined := fields["apiKeySource"]; defined {
		source, ok := raw.(string)
		if !ok {
			return
		}
		if source != "" {
			probe.alternate = true
			return
		}
	}
	switch auth.Method {
	case "claude.ai":
		probe.state = auth.State
	case "none":
		if auth.State == SignedOut {
			probe.state = SignedOut
		}
	case "api_key", "api_key_helper", "oauth_token", "auth_token", "console":
		probe.alternate = true
	default:
		// Older or unrecognized status output does not identify its store.
	}
}

func claudeProfileChangedAuth() Auth {
	return Auth{State: Unknown, Source: "status_command", Detail: "The Claude Code profile changed during the status check."}
}
