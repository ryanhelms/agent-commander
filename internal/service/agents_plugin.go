package service

import (
	"fmt"
	"net/http"
	"sync"

	"agentcommander/internal/agentsoperations"
	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/toolregistry"
)

// The Go half of the Agents system plugin: its restart recovery and its run,
// worker and AG-UI routes. The composition root (system_plugins.go) calls
// these while NewWithTools builds the service; they moved out of the service
// API core unchanged.

type agentsState struct {
	Projects      []*Project
	OutputBatches map[string]outputReceipt
	Runs          []*Run
	PromptParts   map[string][]PromptPart

	launcher Launcher

	// Live state is outside state.json and the endpoint rollback.
	process             sync.Mutex               // order launches and stops across their external effects
	integrateBranch     sync.Mutex               // serialize checked-out branch updates
	liveOutputBatches   map[string]outputReceipt // disposable with the native console window
	operationObservers  map[chan struct{}]string
	workspace           *workspaceProjection // owner-only workspace cache, guarded by service.mu
	readingHistory      map[string]bool
	stoppedHistoryReads map[string]int
	frontendRounds      map[string][]*frontendRound
	liveSource          liveSourceStore
	details             toolDetailStore
}

const topicWorkspaceOutput = "workspace.output" // one worker's live output

func (s *service) agentsState() *agentsState { return stateOwner[agentsState](&s.state) }

func (s *service) registerAgentsState(launcher Launcher) {
	state := &agentsState{Runs: []*Run{}, launcher: launcher}
	registerStateOwner(&s.state, state)
	bindStateField(&s.state, "projects", &state.Projects, nil, func(projects []*Project) bool { return len(projects) != 0 })
	bindStateField(&s.state, "output_batches", &state.OutputBatches, state.durableOutputBatches, hasStateEntries)
	bindStateField(&s.state, "runs", &state.Runs, state.durableRuns, nil)
	bindStateField(&s.state, "prompt_parts", &state.PromptParts, nil, hasStateEntries)
	s.stateCommitted = s.notifyConsole
	s.workspaceSectionChanged = s.updateWorkspaceSection
	s.activeToolUsers = s.activeCoordinators
	s.scopedToolAccess = s.agentToolScope
}

// repairAgentsState supplies the original load-time defaults before startup
// recovery decides whether it needs to settle changes to disk.
func (s *service) repairAgentsState() {
	state := s.agentsState()
	for _, run := range state.Runs {
		if run.Title == "" {
			run.Title = displayTitle(run.Task)
		}
		for _, worker := range run.Workers {
			if worker.Client == "" {
				worker.Client = run.Client
			}
		}
		if run.WorkerLimit == 0 {
			run.WorkerLimit = defaultWorkerLimit
		}
	}
	if state.Runs == nil {
		state.Runs = []*Run{}
	}
}

// activeCoordinators lists the coordinators that may still call scoped tools.
// A worker that is unknown or disconnected may come back, so it stays. The
// caller holds s.mu.
func (s *service) activeCoordinators() map[string]bool {
	active := map[string]bool{}
	for _, run := range s.agentsState().Runs {
		for _, w := range run.Workers {
			if w.Role == "coordinator" && !ended(w.State) {
				active[w.ID] = true
			}
		}
	}
	return active
}

func (s *service) agentToolScope(r *http.Request, actor string) (toolregistry.Scope, error) {
	run, worker := s.worker(actor)
	if run == nil || worker == nil || actor != r.PathValue("worker") || run.ID != r.PathValue("run") ||
		run.Status != "running" || run.CoordinatorID != actor || worker.Role != "coordinator" || worker.Host != "localhost" {
		return toolregistry.Scope{}, denied()
	}
	switch worker.State {
	case "starting", "working", "waiting", "idle":
		return toolregistry.Scope{RunID: run.ID, WorkerID: actor, ProjectPath: run.Path}, nil
	default:
		return toolregistry.Scope{}, denied()
	}
}

// startAgents prepares the agents' in-memory state and recovers the loaded
// runs after a service restart, before any route serves. It reports whether
// the recovery changed durable state; NewWithTools then persists it.
func (s *service) startAgents(stateDir string) (bool, error) {
	s.agentsState().frontendRounds = make(map[string][]*frontendRound)
	if err := s.agentsState().details.open(stateDir); err != nil {
		return false, fmt.Errorf("read transcript settings: %w", err)
	}
	// Agents reattach using their existing credentials. An uncertain launch never
	// creates a second tmux session. Fresh authenticated worker events restore state.
	dirty := s.recoverProjects()
	for _, run := range s.agentsState().Runs {
		dirty = recoverIntegrations(run) || dirty
		for _, w := range run.Workers {
			if run.Status == "running" && w.State != "unknown" && w.State != "disconnected" && w.State != "stopping" && !ended(w.State) {
				if w.isLocalClaudeWorker() && w.ProviderAvailability == providerAvailable &&
					w.Control != nil && w.Control.ActiveTurnID != "" {
					w.ProviderAvailability = providerChecking
				}
				w.State, w.Error = "unknown", "Service restarted. Waiting for evidence from the original worker."
				if w.Control != nil {
					for i := range w.Control.Messages {
						message := &w.Control.Messages[i]
						if message.Status == "processing" {
							message.Status = "delivery_unknown"
							s.markOperationEnd(run, w, message)
							message.End.ConsoleInstance = ""
						}
					}
				}
				dirty = true
			}
		}
		previous := run.Status
		run.refreshOutcome()
		dirty = dirty || previous != run.Status
	}
	return dirty, nil
}

// resumeAgentStops restarts the stops that a service restart interrupted,
// after the recovered state persists. A durable stop request survives a
// daemon restart. Stop targets stable managed IDs.
func (s *service) resumeAgentStops() {
	type interruptedStop struct {
		id      string
		workers []string
	}
	var interrupted []interruptedStop
	for _, run := range s.agentsState().Runs {
		if run.Status != "stopping" {
			continue
		}
		item := interruptedStop{id: run.ID}
		for _, w := range run.Workers {
			if w.State == "stopping" {
				item.workers = append(item.workers, w.ID)
			}
		}
		interrupted = append(interrupted, item)
	}
	var individualStops []string
	for _, run := range s.agentsState().Runs {
		if run.Status != "stopping" && run.Status != "stopped" {
			for _, w := range run.Workers {
				if w.State == "stopping" {
					individualStops = append(individualStops, w.ID)
				}
			}
		}
	}
	for _, item := range interrupted {
		go s.stop(item.id, item.workers)
	}
	for _, id := range individualStops {
		go s.stopOne(id)
	}
}

// registerAgentRoutes adds the Agents system plugin's routes to the service
// mux, each with the auth class and body limit it had in the API core.
func (s *service) registerAgentRoutes(mux *routeMux, operations *operationRoutes) {
	mux.handle("GET /v1/ag-ui/events", ownerOnly, s.streamConsole)
	mux.handle("POST /v1/ag-ui/workers/{worker}/run", ownerOnly, s.streamWorkerRun)
	mux.handle("GET /v1/ag-ui/workers/{worker}/operations/{operation}", ownerOnly, s.observeWorkerRun)
	mux.handle("GET /v1/ag-ui/workers/{worker}/operations", ownerOnly, s.handle(s.workerRunReceipt))
	mux.handle("GET /v1/ag-ui/workers/{worker}", ownerOnly, s.handle(s.workerRunInfo))
	mux.handle("GET /v1/workers/{worker}/history", ownerOnly, s.serveNativeHistoryPage)
	mux.handle("GET /v1/workers/{worker}/provider-sessions", ownerOnly, s.listProviderSessions)
	mux.handle("GET /v1/workers/{worker}/terminal", ownerOnly, s.serveTerminalAttachment)
	mux.handle("POST /v1/workers/{worker}/output", workerOnly(WorkerSelf), s.handleJSONLimit(s.output, 16<<20))
	mux.handle("GET /v1/workers/{worker}/output", workerOnly(WorkerSelf), s.handleJSON(s.outputStream))
	mux.handle("GET /v1/workers/{worker}/live-source/events", ownerOnly, s.streamLiveSource)
	mux.handle("POST /v1/workers/{worker}/live-source", workerOnly(WorkerSelf), s.handleJSONLimit(s.recordLiveSource, 2<<20))
	mux.handle("POST /v1/workers/{worker}/live-source/batch", workerOnly(WorkerSelf), s.handleJSONLimit(s.recordLiveSourceBatch, 2<<20))
	mux.handle("POST /v1/requests/{qid}/reconcile", ownerOrWorker(WorkerSupervisor), s.reconcileSSHReply)
	mux.handle("POST /v1/runs/{run}/integrations", ownerOrWorker(WorkerCoordinator), s.handle(s.beginIntegration))
	mux.handle("POST /v1/workers/{worker}/coding/commit", workerOnly(WorkerSelf), s.hooked(hookCommit, 1<<20, s.commitHookSubject, s.handle(s.codingCommit)))
	mux.handle("POST /v1/workers/{worker}/messages", ownerOrWorker(WorkerSupervisor), s.handlePreparedJSON(func(req *http.Request, actor string) (outcome, error) {
		return s.applyEndpoint(req, actor, s.sendWorkerMessage)
	}, 1<<20, s.prepareWorkerPrompt))
	type route struct {
		auth routeAuth
		op   endpoint
	}
	for pattern, r := range map[string]route{
		"GET /v1/projects":                {ownerOnly, s.listProjects},
		"POST /v1/projects":               {ownerOnly, s.openProject},
		"GET /v1/runs":                    {ownerOrWorker(WorkerProject), s.listRuns},
		"POST /v1/runs":                   {ownerOnly, s.createRun},
		"GET /v1/runs/{run}":              {ownerOrWorker(WorkerProject), s.getRun},
		"POST /v1/runs/{run}/stop":        {ownerOnly, s.stopRun},
		"POST /v1/workers/{worker}/state": {workerOnly(WorkerSelf), s.workerState},
		"POST /v1/ag-ui/workers/{worker}/requests/{qid}/reply":                       {ownerOnly, s.replyToWorkerRun},
		"POST /v1/ag-ui/workers/{worker}/operations/{operation}/tools/{call}/result": {ownerOnly, s.resolveFrontendCall},
		"POST /v1/workers/{worker}/frontend-tools/ready":                             {workerOnly(WorkerSelf), s.frontendToolReady},
		"GET /v1/workers/{worker}/frontend-tools":                                    {workerOnly(WorkerSelf), s.listFrontendTools},
		"POST /v1/workers/{worker}/frontend-tools/calls":                             {workerOnly(WorkerSelf), s.startFrontendCall},
		"GET /v1/workers/{worker}/frontend-tools/calls/{call}":                       {workerOnly(WorkerSelf), s.readFrontendCall},
		"POST /v1/workers/{worker}/frontend-tools/calls/{call}/cancel":               {workerOnly(WorkerSelf), s.cancelFrontendCall},
		"POST /v1/workers/{worker}/result":                                           {workerOnly(WorkerSelf), s.workerResult},
		"POST /v1/workers/{worker}/native-session":                                   {ownerOnly, s.bindNativeSession},
		"POST /v1/workers/{worker}/control":                                          {ownerOnly, s.setWorkerControl},
		"POST /v1/workers/{worker}/control/ready":                                    {workerOnly(WorkerSelf), s.workerControlReady},
		"POST /v1/workers/{worker}/control/finish":                                   {workerOnly(WorkerSelf), s.finishWorkerTurn},
		"POST /v1/workers/{worker}/control/provider-exit":                            {workerOnly(WorkerSelf), s.reportWorkerProviderExit},
		"GET /v1/workers/{worker}/session":                                           {ownerOnly, s.getProviderSessionStatus},
		"POST /v1/workers/{worker}/reattach":                                         {ownerOnly, s.reattachWorker},
		"POST /v1/workers/{worker}/control/reattached":                               {workerOnly(WorkerSelf), s.readyReattachedWorker},
		"POST /v1/workers/{worker}/control/reconcile":                                {workerOnly(WorkerSelf), s.reconcileWorkerProvider},
		"POST /v1/workers/{worker}/control/interrupt/claim":                          {workerOnly(WorkerSelf), s.claimWorkerInterrupt},
		"POST /v1/workers/{worker}/control/interrupt/report":                         {workerOnly(WorkerSelf), s.reportWorkerInterrupt},
		"POST /v1/workers/{worker}/messages/{message}/claim":                         {workerOnly(WorkerSelf), s.claimWorkerMessage},
		"POST /v1/workers/{worker}/interrupt":                                        {ownerOrWorker(WorkerSupervisor), s.interruptWorker},
		"POST /v1/workers/{worker}/messages/{message}/cancel":                        {ownerOnly, s.cancelWorkerMessage},
		"GET /v1/workers/{worker}/tool-details":                                      {ownerOnly, s.readToolDetails},
		"GET /v1/settings/transcript":                                                {ownerOnly, s.readTranscriptSettings},
		"POST /v1/settings/transcript":                                               {ownerOnly, s.setTranscriptSettings},
		"POST /v1/workers/{worker}/stop":                                             {ownerOrWorker(WorkerSupervisor), s.stopWorker},
	} {
		handler := s.handle(r.op)
		if pattern == "POST /v1/runs" {
			handler = validatedRunStart(s.bindingTools(s.hooked(hookRunStart, 1<<20, s.runStartHookSubject, handler)))
		}
		mux.handle(pattern, r.auth, handler)
	}
	// The versioned binding reaches only the protected refusal handler.
	// It does not enable protected execution or share the legacy handler.
	operations.handle(mux, contributions.Owner{ID: agentsPluginID, Version: buildinfo.Current(), System: true},
		agentsoperations.DelegateID, agentsoperations.ProtectedDelegateVersion, "POST /v1/runs/{run}/delegations-v2", ownerOrWorker(WorkerSelf), s.protectedDelegateHandler())
	// Protected run creation remains a distinct, refusal-only owner route.
	mux.handle("POST /v1/protected-runs", ownerOnly, s.protectedRunHandler())
	operations.handle(mux, contributions.Owner{ID: agentsPluginID, Version: buildinfo.Current(), System: true},
		"commander.agents.delegate", 1, "POST /v1/runs/{run}/workers", ownerOrWorker(WorkerSelf), s.handle(s.delegate))
}
