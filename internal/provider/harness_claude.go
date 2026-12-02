package provider

import (
	"errors"
	"os"
	"strings"

	"agent-acp.local/sdks/go/nativehistory"

	"agentcommander/internal/service"
)

var errCodingNeedsManagedACP = errors.New("coding assignments require managed Claude or Codex ACP")

// claudeHarness is Claude's contribution to the harness point. It launches
// the Claude ACP adapter locally, the Claude CLI when the runtime is rolled
// back or a legacy coordinator reattaches, and the Claude ACP adapter on the
// configured SSH host. It reads the history of every session those wrote.
func claudeHarness() harnessContribution {
	return harnessContribution{
		id: "claude",
		claims: func(w service.LaunchSpec) bool {
			return legacyClaudeReattach(w) || remoteLaunch(w)
		},
		serves: func(client string) bool {
			switch strings.ToLower(strings.TrimSpace(client)) {
			case "", "claude", "claude code":
				return true
			}
			return false
		},
		prepare: prepareClaude,
		check: func(string) error {
			_, _, err := claudeRunner()
			return err
		},
		checkFresh: checkFreshClaude,
		checkCoding: func(client string) error {
			if c := strings.ToLower(strings.TrimSpace(client)); c != "claude" && c != "claude code" {
				return errCodingNeedsManagedACP
			}
			_, useACP, err := claudeRunner()
			if err != nil {
				return err
			}
			if !useACP {
				return errCodingNeedsManagedACP
			}
			return nil
		},
		runs: func(j job) bool {
			return j.Harness == "claude" && j.RegisteredACP == nil && j.BuiltinInstance == "" && j.Codex == nil
		},
		config: claudePlanningConfig,
		// The SDK sets the session's model over ACP before accepting its first turn.
		model: managedClaudeModel,
		reads: func(instance string) bool {
			return instance == service.LocalClaudeHarness || instance == service.LegacyClaudeHarness || sshClaudeInstance(instance)
		},
		history: func(native service.NativeSession, cwd string) (historyReader, error) {
			if !sshClaudeInstance(native.HarnessInstance) {
				return nativehistory.ForHarness("claude", cwd), nil
			}
			p, err := configuredSSHProfile()
			if err != nil || native.HarnessInstance != p.harnessInstance() || cwd != p.Checkout {
				return nil, errSSHHistoryUnavailable
			}
			return p.readHistory(cwd), nil
		},
		journal: func(native service.NativeSession) (vendorJournal, bool, error) {
			if sshClaudeInstance(native.HarnessInstance) {
				return vendorJournal{}, false, nil
			}
			return vendorJournal{"Claude", os.Getenv("CLAUDE_CONFIG_DIR")}, true, nil
		},
		hostHistory: func(instance string) (string, bool) {
			alias, ok := strings.CutPrefix(instance, "ssh-")
			alias, suffix := strings.CutSuffix(alias, "-claude")
			return "claude", ok && suffix && sshAlias.MatchString(alias)
		},
	}
}

var errSSHHistoryUnavailable = errors.New("native history is unavailable for this SSH binding")

// legacyClaudeReattach is a local coordinator resuming a session the Claude
// CLI wrote.
func legacyClaudeReattach(w service.LaunchSpec) bool {
	return w.Reattach != nil && w.Reattach.Ref.HarnessInstance == service.LegacyClaudeHarness &&
		w.Role == "coordinator" && (w.Host == "" || w.Host == "localhost")
}

func remoteLaunch(w service.LaunchSpec) bool { return w.Host != "" && w.Host != "localhost" }

// sshClaudeInstance matches the harness instance sshProfile.harnessInstance
// writes.
func sshClaudeInstance(instance string) bool {
	return strings.HasPrefix(instance, "ssh-") && strings.HasSuffix(instance, "-claude")
}

func prepareClaude(l *Local, w service.LaunchSpec) (harnessLaunch, error) {
	switch {
	case legacyClaudeReattach(w):
		executable, err := executablePath("claude", "AGENT_COMMANDER_CLAUDE")
		if err != nil {
			return harnessLaunch{}, err
		}
		return harnessLaunch{executable: executable, unfocused: true}, nil
	case remoteLaunch(w):
		checkout, err := l.WorkerCheckout(w.Host, w.Path, w.Client)
		if err != nil {
			return harnessLaunch{}, err
		}
		if checkout != w.Worktree {
			return harnessLaunch{}, errors.New("SSH checkout changed after worker reservation")
		}
		profile, err := configuredSSHProfile()
		if err != nil {
			return harnessLaunch{}, err
		}
		return harnessLaunch{executable: "/usr/bin/ssh", useACP: true, unfocused: true, harness: "claude", remote: &profile}, nil
	}
	executable, useACP, err := claudeRunner()
	if err != nil {
		return harnessLaunch{}, err
	}
	launch := harnessLaunch{executable: executable, useACP: useACP}
	if useACP {
		launch.harness = "claude"
	}
	return launch, nil
}

// claudeRunner picks the Claude ACP adapter, or the Claude CLI when the
// runtime is rolled back, the focused proof runs, or no adapter is installed
// and none was asked for.
func claudeRunner() (command string, useACP bool, err error) {
	mode, legacy, err := runtimeSelection()
	if err != nil {
		return "", false, err
	}
	if !legacy {
		command, err = localAdapter("claude-agent-acp", "AGENT_COMMANDER_CLAUDE_ACP")
		if err == nil || mode == "acp" || os.Getenv("AGENT_COMMANDER_CLAUDE_ACP") != "" || os.Getenv("AGENT_ACP_HARNESS_DIR") != "" {
			return command, true, err
		}
	}
	command, err = executablePath("claude", "AGENT_COMMANDER_CLAUDE")
	return command, false, err
}
