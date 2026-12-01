package service

// The Go half of the Needs you system plugin: its question, provider
// permission, worker control and elicitation routes. The composition root
// (system_plugins.go) registers its state and routes while NewWithTools
// builds the service.

type needsYouState struct {
	Permissions map[string]providerPermission

	// These maps are guarded by service.mu and live for this service instance.
	// Only Permissions is bound to the persisted state and endpoint rollback.
	elicitations  map[string]*activeElicitation
	toolApprovals map[string]string // question ID to call digest
}

func (s *service) needsYouState() *needsYouState { return stateOwner[needsYouState](&s.state) }

func (s *service) registerNeedsYouState() {
	state := &needsYouState{}
	registerStateOwner(&s.state, state)
	bindStateField(&s.state, "provider_permissions", &state.Permissions, nil, hasStateEntries)
}

// registerNeedsYouRoutes adds the Needs you system plugin's routes to the
// service mux, each with the auth class and body limit it had in the API core.
func (s *service) registerNeedsYouRoutes(mux *routeMux) {
	// A write tool call waits in Needs you for the owner (item 6.4).
	s.approveWrite = s.awaitToolApproval
	mux.handle("GET /v1/workers/{worker}/control", workerOnly(WorkerSelf), s.waitWorkerControl)
	mux.handle("POST /v1/workers/{worker}/elicitations/await", workerOnly(WorkerSelf), s.awaitElicitation)
	mux.handle("GET /v1/workers/{worker}/elicitations", ownerOnly, s.handleJSON(s.listElicitations))
	mux.handle("POST /v1/workers/{worker}/elicitations/{elicitation}/reply", ownerOnly, s.handleJSONLimit(s.answerElicitation, elicitationPayloadLimit))
	mux.handle("POST /v1/workers/{worker}/elicitations/complete", workerOnly(WorkerSelf), s.handleJSONLimit(s.completeElicitation, 1024))
	type route struct {
		auth routeAuth
		op   endpoint
	}
	for pattern, r := range map[string]route{
		"POST /v1/workers/{worker}/questions":                  {workerOnly(WorkerSelf), s.ask},
		"GET /v1/workers/{worker}/questions/{qid}":             {ownerOrWorker(WorkerSelf), s.getQuestion},
		"POST /v1/workers/{worker}/questions/{qid}/withdraw":   {workerOnly(WorkerSelf), s.withdrawQuestion},
		"POST /v1/workers/{worker}/questions/dismiss-provider": {workerOnly(WorkerSelf), s.dismissProviderPermission},
		"POST /v1/requests/{qid}/reply":                        {ownerOrWorker(WorkerSupervisor), s.reply},
	} {
		mux.handle(pattern, r.auth, s.handle(r.op))
	}
}
