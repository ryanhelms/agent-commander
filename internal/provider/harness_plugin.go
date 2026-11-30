package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"agentcommander/internal/plugins"
	"agentcommander/internal/service"
)

// pluginACPCommand is the agentctl subcommand that starts a contributed
// harness's adapter: agentctl plugin-acp STATE PLUGIN VERSION DIGEST HARNESS.
const pluginACPCommand = "plugin-acp"

var errPluginHarnessCoding = errors.New("coding assignments are unavailable in a plugin's harness")

// pluginHarness returns the harness-point contribution for a harness a
// third-party plugin contributes through harnesses.entries, or nil when the
// client names none. Its ID is dotted and starts with the plugin's ID, so it
// can never serve Claude, Codex, a built-in adapter, a registered profile or
// another plugin's harness. It has no claim: a remote host or a legacy
// reattach never reaches it.
//
// The adapter runs only from the installed package, after its digest is
// checked, and only while the plugin is enabled; see plugins.RunHarnessAdapter.
func (l *Local) pluginHarness(client string) (*harnessContribution, error) {
	id := strings.ToLower(strings.TrimSpace(client))
	if !strings.Contains(id, ".") {
		return nil, nil
	}
	h, err := plugins.FindHarness(l.stateDir, id)
	if errors.Is(err, plugins.ErrNoHarness) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	adapter, err := h.AdapterPath(l.stateDir)
	if err != nil {
		return nil, err
	}
	return &harnessContribution{
		id:     id,
		serves: func(c string) bool { return strings.ToLower(strings.TrimSpace(c)) == id },
		prepare: func(l *Local, _ service.LaunchSpec) (harnessLaunch, error) {
			// The runner starts agentctl, which checks the plugin again and
			// starts the adapter with a plugin's environment. The binding
			// fingerprint covers the adapter file and these arguments, so a
			// reattach after an update or a removal is refused.
			profile := acpProfile{Command: l.executable, Args: []string{
				pluginACPCommand, l.stateDir, h.Plugin.ID, h.Plugin.Version, h.Plugin.Digest, id,
			}}
			return harnessLaunch{executable: adapter, useACP: true, unfocused: true, harness: id, registered: &profile}, nil
		},
		check:       func(string) error { return nil },
		checkCoding: func(string) error { return errPluginHarnessCoding },
	}, nil
}

// RunPluginACP is agentctl plugin-acp: it starts a contributed harness's
// adapter on standard input and output.
func RunPluginACP(ctx context.Context, args []string) error {
	if len(args) != 5 {
		return fmt.Errorf("usage: agentctl %s STATE PLUGIN VERSION DIGEST HARNESS", pluginACPCommand)
	}
	return plugins.RunHarnessAdapter(ctx, args[0], args[1], args[2], args[3], args[4])
}
