//go:build commander_inmemory_test

package service

import (
	"context"
	"encoding/json"
	"net/http"
)

// ProjectOpenMemoryFixtureForTest registers the actual Agents routes against a
// synthetic existing project. The injected launch preparation deliberately
// bypasses filesystem verification; this fixture is not authority evidence.
// The returned snapshot function allows tests to check for state mutation.
func ProjectOpenMemoryFixtureForTest() (http.Handler, func() ([]byte, error)) {
	const projectPath = "/synthetic/project-\ufffd"
	s := &service{}
	s.registerBuiltInState(nil)
	s.agentsState().Projects = []*Project{{ID: "p-existing", Path: projectPath, Name: "Synthetic"}}
	mux := newRouteMux()
	s.registerAgentRoutes(mux, &operationRoutes{})
	prepared := launchPreparation{
		input:       launchPrerequisites{path: projectPath, projectOnly: true},
		projectPath: projectPath,
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), launchCheckKey{}, prepared)
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
	snapshot := func() ([]byte, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return json.Marshal(s.state.document(false))
	}
	return handler, snapshot
}
