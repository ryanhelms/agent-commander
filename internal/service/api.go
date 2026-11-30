package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/hosted"
	"agentcommander/internal/pluginstate"
	"agentcommander/internal/toolregistry"
)

type apiError struct {
	code    int
	message string
}

func (e *apiError) Error() string   { return e.message }
func bad(message string) error      { return &apiError{400, message} }
func denied() error                 { return &apiError{403, "operation outside this worker's scope"} }
func missing(what string) error     { return &apiError{404, what + " not found"} }
func conflict(message string) error { return &apiError{409, message} }

type outcome struct {
	body    any
	code    int
	mutated bool
	after   func()
}

func read(v any) outcome    { return outcome{body: v, code: 200} }
func changed(v any) outcome { return outcome{body: v, code: 200, mutated: true} }

type endpoint func(*http.Request, string) (outcome, error)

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
	s := &service{launcher: launcher, tools: binding, consoleInstance: randomID("console-")}
	if err := s.load(stateDir); err != nil {
		return nil, err
	}
	s.pluginState = pluginstate.Open(filepath.Join(stateDir, pluginstate.DirName))
	// Coordinators that outlived a service restart keep the tools bound now.
	for coordinator := range s.activeCoordinators() {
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
	(&noticeRoutes{stateDir: stateDir, bus: bus}).register(mux)
	s.registerSystemPluginRoutes(mux, stateDir, launcher, pluginRoutes.contributions)
	pluginRoutes.register(mux)
	mux.handle("GET /v1/network/coordinator", workerOnly(WorkerCoordinator), s.handleJSON(s.networkCoordinator))
	mux.handle("GET /v1/network/workspace-handoffs/{handoff}", ownerOnly, s.handle(s.getWorkspaceHandoff))
	mux.handle("POST /v1/network/workspace-handoffs/{handoff}", ownerOnly, s.bindingTools(s.handle(s.postWorkspaceHandoff)))
	mux.handle("GET /v1/runs/{run}/workers/{worker}/tools", workerOnly(WorkerCoordinator), s.listScopedTools)
	mux.handle("POST /v1/runs/{run}/workers/{worker}/tools/calls", workerOnly(WorkerCoordinator), s.callScopedTool)
	mux.handle("POST /v1/workers/{worker}/ssh-link", ownerOnly, s.handle(s.workerSSHLink))
	mux.handle("GET /v1/workers/{worker}/control", workerOnly(WorkerSelf), s.waitWorkerControl)
	mux.handle("POST /v1/workers/{worker}/elicitations/await", workerOnly(WorkerSelf), s.awaitElicitation)
	mux.handle("GET /v1/workers/{worker}/elicitations", ownerOnly, s.handleJSON(s.listElicitations))
	mux.handle("POST /v1/workers/{worker}/elicitations/{elicitation}/reply", ownerOnly, s.handleJSONLimit(s.answerElicitation, elicitationPayloadLimit))
	mux.handle("POST /v1/workers/{worker}/elicitations/complete", workerOnly(WorkerSelf), s.handleJSONLimit(s.completeElicitation, 1024))
	mux.handle("GET /v1/health", ownerOnly, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "api": buildinfo.APIVersion, "version": buildinfo.Current()})
	})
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
	if source.Plugins != nil {
		go s.watchTools(source.Plugins.Done())
	}
	return mux, nil
}

func (s *service) handle(op endpoint) http.HandlerFunc {
	return s.handleJSON(func(r *http.Request, actor string) (outcome, error) {
		return s.applyEndpoint(r, actor, op)
	})
}

func (s *service) handleJSON(op endpoint) http.HandlerFunc {
	return s.handleJSONLimit(op, 1<<20)
}

func (s *service) handleJSONLimit(op endpoint, limit int64) http.HandlerFunc {
	return s.handlePreparedJSON(op, limit, nil)
}

func (s *service) handlePreparedJSON(op endpoint, limit int64, prepare func(*http.Request, []byte) (*http.Request, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		// Read the bounded body before taking the shared state lock.
		if r.Method == "POST" {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				respondError(w, bad("request exceeds size limit or could not be read"))
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), bodyKey{}, raw))
			if prepare != nil {
				r, err = prepare(r, raw)
				if err != nil {
					respondError(w, err)
					return
				}
			}
		}
		res, body, err := s.dispatchJSON(r, op)
		if err != nil {
			respondError(w, err)
			return
		}
		if res.after != nil {
			go res.after()
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(res.code)
		_, _ = w.Write(append(body, '\n'))
	}
}

// dispatchJSON keeps state validation and persistence in one transaction. A launch
// can return an external check to run before any mutation, then reenter the
// endpoint with fresh authorization and state.
func (s *service) dispatchJSON(r *http.Request, op endpoint) (outcome, []byte, error) {
	s.mu.Lock()
	actor, err := s.requestActor(r)
	var res outcome
	if err == nil {
		res, err = op(r, actor)
	}
	var check *launchCheck
	if errors.As(err, &check) {
		s.mu.Unlock()
		prepared := check.prepare(r.Context())
		if r.Context().Err() != nil {
			return outcome{}, nil, r.Context().Err()
		}
		return s.dispatchJSON(r.WithContext(context.WithValue(r.Context(), launchCheckKey{}, prepared)), op)
	}
	var body []byte
	if err == nil {
		body, err = json.Marshal(res.body)
	}
	s.mu.Unlock()
	return res, body, err
}

// requestActor requires the service lock.
func (s *service) requestActor(r *http.Request) (string, error) {
	var actor string
	if _, present := r.Header["Authorization"]; present {
		bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		actor = s.state.Tokens[digest(bearer)]
		if !ok || bearer == "" || actor == "" {
			return "", &apiError{401, "invalid worker credential"}
		}
	}
	if access := hosted.From(r.Context()); access != nil && !access.Allowed() {
		return "", denied()
	}
	return actor, nil
}

// applyEndpoint runs with the service lock held. A streaming command shares
// the same durable acceptance and rollback as its ordinary JSON endpoint.
func (s *service) applyEndpoint(r *http.Request, actor string, op endpoint) (outcome, error) {
	if access := hosted.From(r.Context()); access != nil && !access.Allowed() {
		return outcome{}, denied()
	}
	var before []byte
	if r.Method == "POST" {
		before, _ = json.Marshal(&s.state)
	}
	res, err := op(r, actor)
	if err != nil || !res.mutated {
		return res, err
	}
	if err := s.persist(); err != nil {
		var restored database
		if restoreErr := json.Unmarshal(before, &restored); restoreErr != nil {
			panic(restoreErr)
		}
		s.state = restored
		return outcome{}, fmt.Errorf("persist Commander state: %w", err)
	}
	return res, nil
}

func respondError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	var e *apiError
	if errors.As(err, &e) {
		status = e.code
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

type bodyKey struct{}

func decode(r *http.Request, fields any) error {
	b, _ := r.Context().Value(bodyKey{}).([]byte)
	if err := json.Unmarshal(b, fields); err != nil {
		return bad("expected a JSON object")
	}
	return nil
}
func (s *service) canRead(actor string, target *Run) bool {
	if actor == "" {
		return true
	}
	own, _ := s.worker(actor)
	return own != nil && own.Path == target.Path
}

// An empty retry key opts out. Bind a supplied key to the actor, endpoint,
// resource and original arguments; a different payload cannot reuse it.
func (s *service) receipt(req *http.Request, actor string, input any) (key, intent, target string, err error) {
	raw := req.Header.Get("Idempotency-Key")
	var envelope struct {
		Key string `json:"idempotency_key"`
	}
	if e := decode(req, &envelope); e != nil {
		err = e
		return
	}
	if raw != "" && envelope.Key != "" && raw != envelope.Key {
		err = bad("conflicting idempotency keys")
		return
	}
	if raw == "" {
		raw = envelope.Key
	}
	if raw == "" {
		return
	}
	if len(raw) > 256 {
		err = bad("Idempotency-Key exceeds 256 bytes")
		return
	}
	payload, _ := json.Marshal(input)
	key = receiptKey(receiptActor(req, actor), req.URL.Path, raw)
	intent = digest(string(payload))
	if rec, ok := s.state.Receipts[key]; ok {
		if rec.Intent != intent {
			err = conflict("idempotency key already used for another operation")
			return
		}
		target = rec.Target
	}
	return
}

func receiptKey(actor, path, requestID string) string {
	return digest(actor + "\x00" + path + "\x00" + requestID)
}

func receiptActor(r *http.Request, local string) string {
	if access := hosted.From(r.Context()); access != nil {
		return access.ReceiptActor()
	}
	return local
}
func (s *service) remember(key, intent, target string) {
	if key != "" {
		s.state.Receipts[key] = retryReceipt{Intent: intent, Target: target}
	}
}

func (s *service) own(req *http.Request, actor string) (*Run, *Worker, error) {
	r, w := s.worker(req.PathValue("worker"))
	if w == nil {
		return nil, nil, missing("worker")
	}
	if actor != w.ID {
		return nil, nil, denied()
	}
	if r.Status == "stopping" || r.Status == "stopped" || w.State == "stopping" || w.State == "stopped" {
		return nil, nil, conflict("run or worker is stopping or stopped")
	}
	return r, w, nil
}

func (s *service) ask(req *http.Request, actor string) (outcome, error) {
	r, w, err := s.own(req, actor)
	if err != nil {
		return outcome{}, err
	}
	var in struct {
		Question           string
		Choices            []QuestionChoice `json:",omitempty"`
		ProviderTurn       string           `json:"provider_turn,omitempty"`
		ProviderRequest    string           `json:"provider_request,omitempty"`
		ProviderToolCallID string           `json:"provider_tool_call_id,omitempty"`
	}
	if err := decode(req, &in); err != nil {
		return outcome{}, err
	}
	if strings.TrimSpace(in.Question) == "" {
		return outcome{}, bad("question is required")
	}
	if err := validateChoices(in.Choices); err != nil {
		return outcome{}, err
	}
	key, intent, target, err := s.receipt(req, actor, in)
	if err != nil {
		return outcome{}, err
	}
	if target != "" {
		_, q := s.question(target)
		return read(q), nil
	}
	sessionPermission := in.ProviderTurn == ACPSessionPermissionScope && w.PeerCapabilities != nil &&
		w.PeerCapabilities.ProtocolVersion == 2
	if in.ProviderTurn != "" || in.ProviderRequest != "" {
		if in.ProviderTurn == "" || !sessionPermission && in.ProviderTurn != activeProviderTurn(w) ||
			in.ProviderRequest == "" || len(in.ProviderRequest) > 256 || len(in.Choices) == 0 {
			return outcome{}, conflict("permission does not match the active provider turn")
		}
		if !sessionPermission && w.Control != nil && w.Control.InterruptClaimed {
			return read(Question{Status: "cancelled"}), nil
		}
	}
	if ended(w.State) && !(sessionPermission && w.Role == "worker" && w.State == "completed" &&
		w.Control != nil && r.Status == "running" && !w.providerBlocksControl()) {
		return outcome{}, conflict("worker has ended")
	}
	if w.State == "disconnected" {
		return outcome{}, conflict("SSH worker disconnected; reconcile the original session first")
	}
	q := &Question{ID: randomID("q-"), WorkerID: w.ID, Question: formatQuestion(in.Question, in.Choices), Status: "pending", Choices: in.Choices}
	if in.ProviderTurn != "" {
		if len(in.ProviderToolCallID) <= 256 {
			q.ProviderToolCallID = in.ProviderToolCallID
		}
		if s.state.Permissions == nil {
			s.state.Permissions = make(map[string]providerPermission)
		}
		s.state.Permissions[q.ID] = providerPermission{Turn: in.ProviderTurn, Request: in.ProviderRequest}
	}
	r.Requests = append(r.Requests, q)
	s.remember(key, intent, q.ID)
	return outcome{q, 201, true, nil}, nil
}
func (s *service) getQuestion(req *http.Request, actor string) (outcome, error) {
	r, q := s.question(req.PathValue("qid"))
	if q == nil || q.WorkerID != req.PathValue("worker") {
		return outcome{}, missing("question")
	}
	if !s.canRead(actor, r) {
		return outcome{}, denied()
	}
	if actor == q.WorkerID && q.Status == "answered" {
		_, worker := s.worker(q.WorkerID)
		if q.Delivery == "unknown" || worker.State == "disconnected" {
			return outcome{}, conflict("reply cannot be delivered to the disconnected SSH session")
		}
	}
	return read(q), nil
}

func (s *service) withdrawQuestion(req *http.Request, actor string) (outcome, error) {
	_, w, err := s.own(req, actor)
	if err != nil {
		return outcome{}, err
	}
	_, q := s.question(req.PathValue("qid"))
	if q == nil || q.WorkerID != w.ID {
		return outcome{}, missing("question")
	}
	if _, providerPermission := s.state.Permissions[q.ID]; providerPermission || len(q.Choices) != 0 {
		return outcome{}, conflict("provider permission requests cannot be withdrawn as ordinary questions")
	}
	switch q.Status {
	case "cancelled":
		return read(q), nil
	case "pending":
		q.Status = "cancelled"
		return changed(q), nil
	default:
		return outcome{}, conflict("only pending questions can be withdrawn")
	}
}

func (s *service) reply(req *http.Request, actor string) (outcome, error) {
	r, q := s.question(req.PathValue("qid"))
	if q == nil {
		return outcome{}, missing("question")
	}
	_, w := s.worker(q.WorkerID)
	if actor != "" && (actor == w.ID || (actor != r.CoordinatorID && actor != w.ParentID)) {
		return outcome{}, denied()
	}
	var in struct {
		Answer     string
		Generation *int
	}
	if err := decode(req, &in); err != nil {
		return outcome{}, err
	}
	if strings.TrimSpace(in.Answer) == "" {
		return outcome{}, bad("answer is required")
	}
	if len(q.Choices) > 0 && !slices.ContainsFunc(q.Choices, func(choice QuestionChoice) bool { return choice.ID == in.Answer }) {
		return outcome{}, bad("reply with the exact ID of an offered choice")
	}
	if q.Status == "answered" {
		if q.Answer != in.Answer {
			return outcome{}, conflict("request already answered")
		}
		return read(q), nil
	}
	if w.State == "disconnected" {
		return outcome{}, conflict("SSH worker disconnected; the original request is retained")
	}
	if actor != "" && w.Control != nil && w.Control.Held {
		return outcome{}, conflict("developer holds worker input")
	}
	// Native worker replies are bound to the input grant the developer saw. The
	// explicit owner API still accepts unversioned replies from existing clients.
	if actor == "" && w.ID != r.CoordinatorID && in.Generation != nil &&
		(w.Control == nil || !w.Control.Held || w.Control.Generation != *in.Generation) {
		return outcome{}, conflict("worker input control changed before the reply")
	}
	backgroundPermission := w.Role == "worker" && w.State == "completed" && w.Control != nil &&
		r.Status == "running" && !w.providerBlocksControl() &&
		s.state.Permissions[q.ID].Turn == ACPSessionPermissionScope
	if q.Status != "pending" || r.Status == "stopping" || r.Status == "stopped" ||
		w.State == "stopping" || ended(w.State) && !backgroundPermission {
		return outcome{}, conflict("the requesting worker is no longer running")
	}
	q.Answer, q.Status = in.Answer, "answered"
	if w.Host != "" && w.Host != "localhost" {
		q.Delivery = "unconfirmed"
	}
	return changed(q), nil
}
