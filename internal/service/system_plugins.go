package service

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/events"
	"agentcommander/internal/linear"
	"agentcommander/internal/notices"
	"agentcommander/internal/pluginstate"
	"agentcommander/internal/toolregistry"
	pluginapi "agentcommander/plugin-api"
)

// The service's composition root: the one place that names the Go halves of
// the compiled-in system plugins, as SystemPlugins.all does for the app.
// owners.service.txt marks this file root. Each plan item brings its system
// plugin's routes and recovery here as they move out of the service API core.

// New binds the given tools for the life of the service. Grants bind live.
func New(stateDir string, launcher Launcher, tools ...toolregistry.Tool) (http.Handler, error) {
	return NewWithTools(stateDir, launcher, ToolSource{Compiled: tools})
}

// NewWithTools binds scoped tools from source. With a plugin host, installs,
// upgrades and removals bind while the service runs, until the host closes.
func NewWithTools(stateDir string, launcher Launcher, source ToolSource) (http.Handler, error) {
	binding, err := newToolBinding(stateDir, source)
	if err != nil {
		return nil, err
	}
	s := &service{tools: binding, consoleInstance: randomID("console-")}
	s.registerBuiltInState(launcher)
	s.hooks = newHookRunner(s, stateDir, binding)
	if err := s.load(stateDir); err != nil {
		return nil, err
	}
	s.repairAgentsState()
	s.pluginState = pluginstate.Open(filepath.Join(stateDir, pluginstate.DirName))
	if err := s.startWorkspaces(); err != nil {
		return nil, err
	}
	// Coordinators that outlived a service restart keep the tools bound now.
	for coordinator := range s.activeToolUsers() {
		binding.pin(coordinator)
	}
	dirty, err := s.startSystemPlugins(stateDir)
	if err != nil {
		return nil, err
	}
	if dirty {
		if err := s.persist(); err != nil {
			return nil, err
		}
	}
	s.resumeSystemPlugins()
	mux := newRouteMux()
	s.mu.Lock()
	bus := s.eventBus()
	s.mu.Unlock()
	pluginRoutes := newPluginRoutes(stateDir, binding, s.syncTools, bus)
	operations := &operationRoutes{}
	noticeSources := notices.Reader{catalogNoticeSource(), notices.PluginSource()}
	(&noticeRoutes{stateDir: stateDir, bus: bus, sources: noticeSources}).register(mux)
	s.registerSystemPluginRoutes(mux, stateDir, launcher, pluginRoutes.contributions, operations)
	pluginRoutes.register(mux)
	s.registerHookRoutes(mux)
	mux.handle("GET /v1/runs/{run}/workers/{worker}/tools", workerOnly(WorkerCoordinator), s.listScopedTools)
	mux.handle("POST /v1/runs/{run}/workers/{worker}/tools/calls", workerOnly(WorkerCoordinator), s.callScopedTool)
	mux.handle("GET /v1/health", ownerOnly, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "api": buildinfo.APIVersion, "version": buildinfo.Current()})
	})
	if source.Plugins != nil {
		go s.watchTools(source.Plugins.Done())
	}
	return &operationHandler{routeMux: mux, operations: operations, contributions: pluginRoutes.contributions}, nil
}

func newPluginRoutes(stateDir string, binding *toolBinding, sync func(), bus *events.Bus) *pluginRoutes {
	return bindPluginRoutes(stateDir, binding, sync, bus, systemContributionProblems)
}

// systemContributionProblems combines each feature's diagnostics without
// modifying its returned map or discarding another feature's problems.
func systemContributionProblems(snapshot pluginapi.ContributionSnapshot) map[string][]string {
	problems := map[string][]string{}
	for _, check := range []func(pluginapi.ContributionSnapshot) map[string][]string{
		harnessContributionProblems,
		operationContributionProblems,
	} {
		for owner, list := range check(snapshot) {
			problems[owner] = append(problems[owner], list...)
		}
	}
	return problems
}

// registerBuiltInState runs before state.json is read.
func (s *service) registerBuiltInState(launcher Launcher) {
	s.registerCredentials()
	s.registerAgentsState(launcher)
	s.registerWorkspacesState()
	s.registerNeedsYouState()
	s.registerTeamsState()
}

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
func (s *service) registerSystemPluginRoutes(mux *routeMux, stateDir string, launcher Launcher, registry *contributions.Registry, operations *operationRoutes) {
	s.registerHarnessRoutes(mux, stateDir, launcher, registry)
	s.registerAgentRoutes(mux, operations)
	s.registerWorkspaceRoutes(mux, operations)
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
		registerOperationPoints,
		registerWorkspaceOperations,
		registerHarnessesPlugin,
		registerAgentsPoints,
		registerNeedsYouPoints,
		registerRepositoryPoints,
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

// CompiledTools collects the system plugins' scoped tool registrations.
func CompiledTools(stateDir string) []toolregistry.Tool {
	return linear.Tools(stateDir)
}

// CompiledToolIDs reserves IDs from the same registrations used at startup.
func CompiledToolIDs() []string {
	tools := CompiledTools("")
	ids := make([]string, 0, len(tools))
	for _, tool := range tools {
		ids = append(ids, tool.Descriptor.ID)
	}
	return ids
}
