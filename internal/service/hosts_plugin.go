package service

// The Go half of the Hosts system plugin: its service route. The composition
// root (system_plugins.go) calls this while NewWithTools builds the service;
// the route moved out of the service API core unchanged.

// registerHostRoutes adds the Hosts system plugin's route to the service mux,
// with the auth class it had in the API core.
func (s *service) registerHostRoutes(mux *routeMux) {
	mux.handle("POST /v1/workers/{worker}/ssh-link", ownerOnly, s.handle(s.workerSSHLink))
}
