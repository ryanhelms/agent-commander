package service

import (
	"errors"

	"agentcommander/internal/contributions"
	"agentcommander/internal/linear"
)

// The service's composition root: the one place that names the Go halves of
// the compiled-in system plugins, as SystemPlugins.all does for the app.
// owners.txt marks this file root. It holds direct calls and the compiled-in
// tool IDs only; each plugin's code lives in that plugin's own files. A
// system plugin whose routes or recovery still sit in the service API core
// (api.go) moves here when its plan item moves it.

// startSystemPlugins runs each system plugin's start-up on the loaded state,
// before any route serves. It reports whether durable state changed.
func (s *service) startSystemPlugins(stateDir string) (bool, error) {
	// No open request can run a write tool that waited before a restart.
	retired := s.retireToolApprovals()
	dirty, err := s.startAgents(stateDir)
	return dirty || retired, err
}

// resumeSystemPlugins runs after the state that startSystemPlugins changed
// has persisted.
func (s *service) resumeSystemPlugins() {
	s.resumeAgentStops()
}

// registerSystemPluginRoutes adds each system plugin's routes to the mux.
func (s *service) registerSystemPluginRoutes(mux *routeMux, stateDir string, launcher Launcher, registry *contributions.Registry) {
	s.registerHarnessRoutes(mux, stateDir, launcher, registry)
	s.registerAgentRoutes(mux)
	s.registerNetworkRoutes(mux)
	s.registerTeamRoutes(mux)
	s.registerHostRoutes(mux)
	s.registerNeedsYouRoutes(mux)
}

// registerSystemPluginPoints declares each system plugin's extension points
// and puts its own entries, before the first plugin sync, so a third-party
// entry is published at once and never waits. A point's owner declares before
// another system plugin contributes to it. One plugin's failure does not stop
// the others; the error joins them all.
func registerSystemPluginPoints(registry *contributions.Registry) error {
	var failed []error
	for _, register := range []func(*contributions.Registry) error{
		registerHarnessesPlugin,
		registerAgentsPoints,
		registerTeamsPoints,
		registerLinearPlugin,
		registerShellPoints,
	} {
		if err := register(registry); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// compiledToolIDs are the IDs of the tools agentctl compiles in, which a
// plugin release may not claim. agentctl's composition root
// (cmd/agentctl/system_plugins.go) lists the same IDs.
func compiledToolIDs() []string { return []string{linear.IssueReadID} }
