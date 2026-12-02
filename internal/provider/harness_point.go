package provider

import (
	"agent-acp.local/sdks/go/runtime"

	"agentcommander/internal/service"
)

// harnessContribution is one harness at the harness extension point
// (harnesses.entries and history.readers in the plugin platform catalog). It
// supplies the harness's launcher and its history reader. Claude and Codex
// are the compiled-in contributions; the Harnesses system plugin will publish
// them through the contribution registry (plan item 4.2).
//
// The point is an ordered first-match lookup. A launch that no contribution
// accepts, and a persisted harness instance that no contribution reads, fall
// back to the remaining launch chain: built-in adapters and registered ACP
// profiles.
type harnessContribution struct {
	// id is the harness's name in a launch record's Harness field.
	id string

	// Launcher half.

	// claims accepts a launch only this harness serves, ahead of built-in
	// adapters and registered profiles: a reattach to its own persisted
	// session, or a remote host it runs on.
	claims func(w service.LaunchSpec) bool
	// serves reports whether this is the managed harness for a client name.
	// Built-in adapters and registered profiles of the same name come first.
	serves func(client string) bool
	// prepare chooses the executable and the harness fields of the launch
	// record.
	prepare func(l *Local, w service.LaunchSpec) (harnessLaunch, error)
	// check reports whether a client this harness serves can start now.
	check func(client string) error
	// checkFresh optionally replaces check for admission of a new local launch.
	checkFresh func(client string) error
	// checkCoding reports whether the client can take a coding assignment.
	// Nil means it cannot.
	checkCoding func(client string) error
	// runs reports whether the runner opens a launch record with this
	// harness's session configuration.
	runs func(j job) bool
	// config is the runner's session configuration for the launch record.
	config func(j job) (runtime.Config, error)
	// model is the model the runner asks for when it opens a new session.
	model string

	// History reader half.

	// reads reports whether this harness wrote a persisted harness instance.
	reads func(instance string) bool
	// history returns the passive reader for a session the harness wrote. A
	// nil reader means the harness keeps no readable history.
	history func(native service.NativeSession, cwd string) (historyReader, error)
	// journal returns the supplementary vendor journal. Nil, or a false
	// result, means the harness has none.
	journal func(native service.NativeSession) (vendorJournal, bool, error)
	// hostHistory names the native reader the host side of an SSH history
	// read uses, and whether the instance may be read there.
	hostHistory func(instance string) (reader string, valid bool)
}

// harnessLaunch is what a launcher decides for one launch.
type harnessLaunch struct {
	executable string
	// useACP runs the executable as an ACP adapter; otherwise it is the
	// Claude CLI.
	useACP bool
	// unfocused turns the focused-proof runner off for this launch.
	unfocused       bool
	harness         string
	remote          *sshProfile
	codex           *managedCodex
	registered      *acpProfile
	registeredEnv   map[string]string
	builtinInstance string
}

// harnessContributions lists the point's contributions in lookup order.
func harnessContributions() []harnessContribution {
	return []harnessContribution{claudeHarness(), codexHarness()}
}

func firstHarness(match func(harnessContribution) bool) *harnessContribution {
	for _, h := range harnessContributions() {
		if match(h) {
			return &h
		}
	}
	return nil
}

// claimingHarness returns the contribution that claims a launch ahead of
// built-in adapters and registered profiles.
func claimingHarness(w service.LaunchSpec) *harnessContribution {
	return firstHarness(func(h harnessContribution) bool { return h.claims != nil && h.claims(w) })
}

// servingHarness returns the managed harness for a client name.
func servingHarness(client string) *harnessContribution {
	return firstHarness(func(h harnessContribution) bool { return h.serves != nil && h.serves(client) })
}

// runningHarness returns the contribution whose session configuration the
// runner uses for a launch record.
func runningHarness(j job) *harnessContribution {
	return firstHarness(func(h harnessContribution) bool { return h.runs != nil && h.runs(j) })
}

// readingHarness returns the contribution that reads a persisted harness
// instance.
func readingHarness(instance string) *harnessContribution {
	return firstHarness(func(h harnessContribution) bool { return h.reads != nil && h.reads(instance) })
}
