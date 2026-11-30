package service

// The Go half of the Network system plugin: its service route. The
// composition root (system_plugins.go) calls this while NewWithTools builds
// the service; the route moved out of the service API core unchanged.

// registerNetworkRoutes adds the Network system plugin's route to the service
// mux, with the auth class it had in the API core.
func (s *service) registerNetworkRoutes(mux *routeMux) {
	mux.handle("GET /v1/network/coordinator", workerOnly(WorkerCoordinator), s.handleJSON(s.networkCoordinator))
}
