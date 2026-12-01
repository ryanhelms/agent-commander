package service

import "agentcommander/internal/pluginstate"

// Network owns the coordinator identity check and the private receipt ingress.
func (s *service) registerNetworkRoutes(mux *routeMux, operations *pluginstate.Handle) {
	mux.handle("GET /v1/network/coordinator", workerOnly(WorkerCoordinator), s.handleJSON(s.networkCoordinator))
	mux.handle("POST /v1/network/coordinator-operation", ownerOnly,
		requireOwnerUnix(s.handleJSONLimit(s.recordNetworkOperation(operations), 16<<10)))
}
