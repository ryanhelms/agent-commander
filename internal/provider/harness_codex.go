package provider

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"agent-acp.local/sdks/go/nativehistory"
	"agent-acp.local/sdks/go/runtime"

	"agentcommander/internal/service"
)

const managedCodexPrefix = "local-managed-codex-"

// codexHarness is Codex's contribution to the harness point. It launches the
// Codex ACP adapter against the managed Codex profile and reads the history
// of sessions it wrote, and of older sessions from the default Codex
// profile.
func codexHarness() harnessContribution {
	check := func(client string, coding bool) error {
		if _, _, err := codexRunner(client); err != nil {
			return err
		}
		profile, err := configuredManagedCodex()
		if err != nil {
			return err
		}
		if coding {
			if err := profile.checkCodingVersion(context.Background()); err != nil {
				return err
			}
		}
		return profile.checkLogin()
	}
	return harnessContribution{
		id: "codex",
		serves: func(client string) bool {
			return strings.ToLower(strings.TrimSpace(client)) == "codex"
		},
		prepare: func(_ *Local, w service.LaunchSpec) (harnessLaunch, error) {
			executable, _, err := codexRunner(w.Client)
			if err != nil {
				return harnessLaunch{}, err
			}
			managed, err := configuredManagedCodex()
			if err != nil {
				return harnessLaunch{}, err
			}
			return harnessLaunch{executable: executable, useACP: true, harness: "codex", codex: &managed}, nil
		},
		check:       func(client string) error { return check(client, false) },
		checkCoding: func(client string) error { return check(client, true) },
		runs:        func(j job) bool { return j.Codex != nil },
		config: func(j job) (runtime.Config, error) {
			return j.Codex.config(j)
		},
		reads: func(instance string) bool {
			return instance == "local-codex" || strings.HasPrefix(instance, managedCodexPrefix)
		},
		history: func(native service.NativeSession, cwd string) (historyReader, error) {
			if !strings.HasPrefix(native.HarnessInstance, managedCodexPrefix) {
				return nativehistory.ForHarness("codex", cwd), nil
			}
			p, err := configuredManagedCodex()
			if err != nil || native.HarnessInstance != p.instance() {
				return nil, errors.New("native history is unavailable for this managed Codex profile")
			}
			return p.readHistory(cwd), nil
		},
		journal: func(native service.NativeSession) (vendorJournal, bool, error) {
			if !strings.HasPrefix(native.HarnessInstance, managedCodexPrefix) {
				return vendorJournal{"Codex", os.Getenv("CODEX_HOME")}, true, nil
			}
			profile, err := managedCodexProfile()
			if err != nil || (managedCodex{Profile: profile}).instance() != native.HarnessInstance {
				return vendorJournal{}, false, errors.New("native journal is unavailable for this managed Codex profile")
			}
			return vendorJournal{"Codex", profile}, true, nil
		},
		hostHistory: func(instance string) (string, bool) {
			if !strings.HasPrefix(instance, managedCodexPrefix) {
				return "codex", false
			}
			profile, err := configuredManagedCodex()
			return "codex", err == nil && profile.instance() == instance && os.Getenv("CODEX_HOME") == profile.Profile
		},
	}
}

// codexRunner picks the Codex ACP adapter. Codex has no CLI fallback, so a
// rolled-back runtime or the focused proof leaves it unavailable.
func codexRunner(client string) (string, bool, error) {
	_, legacy, err := runtimeSelection()
	if err != nil {
		return "", false, err
	}
	if legacy {
		return "", false, fmt.Errorf("managed provider unavailable: %s", client)
	}
	command, err := localAdapter("codex-acp", "AGENT_COMMANDER_CODEX_ACP")
	return command, true, err
}
