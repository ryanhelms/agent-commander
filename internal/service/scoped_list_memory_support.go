//go:build commander_inmemory_test

package service

import "net/http"

// ScopedListMemoryHandlerForTest registers the real Agents routes over
// synthetic in-memory state. It is only available to tagged tests.
func ScopedListMemoryHandlerForTest() http.Handler {
	s := &service{}
	s.registerBuiltInState(nil)
	stateOwner[workspacesState](&s.state).Personal = &LocalWorkspace{ID: "w+one", Name: "Synthetic"}
	s.agentsState().Projects = []*Project{
		{ID: "p+one", WorkspaceID: "w+one"},
		{ID: "p-other", WorkspaceID: "w-other"},
	}
	s.agentsState().Runs = []*Run{
		{ID: "r-wanted", ProjectID: "p+one"},
		{ID: "r-other", ProjectID: "p-other"},
	}
	mux := newRouteMux()
	s.registerAgentRoutes(mux, &operationRoutes{})
	return mux
}
