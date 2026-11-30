package service

// The Go half of the Teams system plugin: its workspace hand-off routes. The
// composition root (system_plugins.go) calls this while NewWithTools builds
// the service; the routes moved out of the service API core unchanged. The
// hand-off record (workspaceHandoff) is still part of the state file's types
// in store.go.

// registerTeamRoutes adds the Teams system plugin's routes to the service
// mux, each with the auth class and wrappers it had in the API core.
func (s *service) registerTeamRoutes(mux *routeMux) {
	mux.handle("GET /v1/network/workspace-handoffs/{handoff}", ownerOnly, s.handle(s.getWorkspaceHandoff))
	mux.handle("POST /v1/network/workspace-handoffs/{handoff}", ownerOnly, s.bindingTools(s.hooked(hookHandoff, 1<<20, s.handoffHookSubject, s.handle(s.postWorkspaceHandoff))))
}
