package service

import (
	"agentcommander.network/hostkit"

	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"agentcommander.network/hostkit/argumentdigest"
	"agentcommander/internal/worktrees"
)

// The Agents system plugin's run and worker endpoints: runs, delegation,
// runner output, worker state and results, and stopping a run; and the run
// lifecycle behind them: a run's outcome, a new worker, launch and stop.
// They moved here unchanged from the service API core (api.go) and the state
// store (store.go); agents_plugin.go registers their routes.

type LaunchSpec struct {
	ID, RunID, ParentID, Name, Task, Role, Path, Token, Client string
	Host, Worktree                                             string
	CodingSource                                               *worktrees.Checkout
	Reattach                                                   *ReattachSpec `json:",omitempty"`
	WorkspaceCoordinator                                       bool          `json:",omitempty"`
	ChatReplyOnly                                              bool          `json:",omitempty"`
}

type Launcher interface {
	Launch(context.Context, LaunchSpec) error
	Stop(context.Context, string) error
}

type hostPlacement interface {
	WorkerCheckout(host, localCheckout, client string) (string, error)
}

type Worker struct {
	ID                   string               `json:"id"`
	Name                 string               `json:"name"`
	Role                 string               `json:"role"`
	ParentID             string               `json:"parent_id"`
	RunID                string               `json:"run_id"`
	State                string               `json:"state"`
	Host                 string               `json:"host"`
	Worktree             string               `json:"worktree"`
	Branch               string               `json:"branch,omitempty"`
	Client               string               `json:"client,omitempty"`
	CreatedAt            string               `json:"created_at,omitempty"`
	Task                 string               `json:"task"`
	Output               string               `json:"output"`
	Error                string               `json:"error,omitempty"`
	Result               string               `json:"result,omitempty"`
	Console              []ConsoleEvent       `json:"console,omitempty"`
	Control              *WorkerControl       `json:"control,omitempty"`
	NativeSession        *NativeSession       `json:"native_session,omitempty"`
	ProviderBinding      string               `json:"provider_binding,omitempty"`
	PeerCapabilities     *SessionCapabilities `json:"peer_session_capabilities,omitempty"`
	Connection           string               `json:"connection,omitempty"`
	Coding               *worktrees.Checkout  `json:"coding,omitempty"`
	Handoff              *CodingHandoff       `json:"handoff,omitempty"`
	FrontendTools        bool                 `json:"frontend_tools,omitempty"`
	Telemetry            *WorkerTelemetry     `json:"telemetry,omitempty"`
	ClaudeProgress       *ClaudeProgress      `json:"claude_progress,omitempty"`
	ProviderAvailability string               `json:"provider_availability,omitempty"`
}

type Run struct {
	ID                          string         `json:"id"`
	Project                     string         `json:"project"`
	ProjectID                   string         `json:"project_id,omitempty"`
	Path                        string         `json:"path"`
	Task                        string         `json:"task"`
	Title                       string         `json:"title,omitempty"`
	Branch                      string         `json:"branch,omitempty"`
	CreatedAt                   string         `json:"created_at,omitempty"`
	Client                      string         `json:"client"`
	CoordinatorID               string         `json:"coordinator_id"`
	Workers                     []*Worker      `json:"workers"`
	Requests                    []*Question    `json:"requests"`
	Status                      string         `json:"status"`
	WorkerLimit                 int            `json:"worker_limit"`
	TestCommand                 []string       `json:"test_command,omitempty"`
	Integrations                []*Integration `json:"integrations,omitempty"`
	WorkspaceHandoffDestination string         `json:"workspace_handoff_destination,omitempty"`
	InitialWorkspaceHandoffID   string         `json:"initial_workspace_handoff_id,omitempty"`
}

func (s *service) run(id string) *Run {
	for _, r := range s.agentsState().Runs {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func (s *service) worker(id string) (*Run, *Worker) {
	for _, r := range s.agentsState().Runs {
		for _, w := range r.Workers {
			if id == w.ID {
				return r, w
			}
		}
	}
	return nil, nil
}

const defaultWorkerLimit = 10

func displayTitle(text string) string {
	const limit = 72
	for line := range strings.SplitSeq(text, "\n") {
		title := strings.TrimSpace(line)
		if title == "" {
			continue
		}
		runes := []rune(title)
		if len(runes) > limit {
			return string(runes[:limit-1]) + "…"
		}
		return title
	}
	return ""
}

// Workers in the local planning slice share the run's checkout. Capture its
// branch once at run creation so reopening a run cannot relabel its history.
func checkoutBranch(ctx context.Context, dir string) string {
	ctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "symbolic-ref", "--quiet", "HEAD")
	cmd.Dir = dir
	// An inherited GIT_DIR or GIT_WORK_TREE can point at a different checkout.
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
	cmd.WaitDelay = 100 * time.Millisecond
	ref, err := cmd.Output()
	if err != nil {
		return ""
	}
	branch, ok := strings.CutPrefix(strings.TrimSpace(string(ref)), "refs/heads/")
	if !ok {
		return ""
	}
	return branch
}

func (r *Run) activeWorkers() int {
	count := 0
	for _, w := range r.Workers {
		if w.Role == "worker" && w.State != "failed" && w.State != "completed" && w.State != "stopped" {
			count++
		}
	}
	return count
}

func ended(state string) bool { return state == "completed" || state == "failed" || state == "stopped" }

func (s *service) canRead(actor string, target *Run) bool {
	if actor == "" {
		return true
	}
	own, _ := s.worker(actor)
	if own == nil {
		return false
	}
	if own == target {
		return true
	}
	return own.ProjectID != "" && own.ProjectID == target.ProjectID && own.Path == target.Path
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

func (s *service) listRuns(req *http.Request, actor string) (outcome, error) {
	query, err := url.ParseQuery(req.URL.RawQuery)
	if err != nil {
		return outcome{}, bad("invalid run query")
	}
	projectIDs, filtered := query["project_id"]
	if filtered && (len(projectIDs) != 1 || projectIDs[0] == "") {
		return outcome{}, bad("provide one nonempty project_id")
	}
	runs := []*Run{}
	for _, r := range s.agentsState().Runs {
		if s.canRead(actor, r) && (!filtered || r.ProjectID == projectIDs[0]) {
			runs = append(runs, r)
		}
	}
	if filtered {
		return read(map[string]any{"runs": runs, "applied_filter": map[string]string{"project_id": projectIDs[0]}}), nil
	}
	return read(map[string]any{"runs": runs}), nil
}
func (s *service) getRun(req *http.Request, actor string) (outcome, error) {
	r := s.run(req.PathValue("run"))
	if r == nil {
		return outcome{}, missing("run")
	}
	if !s.canRead(actor, r) {
		return outcome{}, denied()
	}
	if query := req.URL.Query(); query.Get("view") == "workspace-anchor" {
		anchor := map[string]string{
			"id": r.ID, "path": r.Path, "client": r.Client, "status": r.Status,
			"coordinator_id": r.CoordinatorID, "workspace_handoff_destination": r.WorkspaceHandoffDestination,
		}
		if query.Get("feature") == "managed-chat" {
			anchor["managed_chat_reply"] = "supported"
			anchor["managed_chat_messages"] = "supported"
			anchor["managed_chat_codex"] = "supported"
		}
		return read(anchor), nil
	}
	if req.URL.Query().Get("view") == "ag-ui" {
		projected := aguiRun{Run: *r, Workers: make([]aguiWorker, len(r.Workers))}
		projected.Run.Workers = nil
		for i, worker := range r.Workers {
			projected.Workers[i].Worker = *worker
			projected.Workers[i].projectMessages()
		}
		return read(projected), nil
	}
	return read(r), nil
}

// validateRunStartInput checks the original JSON before typed decoding can
// replace Unicode or collapse aliases. Unknown fields retain their legacy
// meaning, but invalid Unicode and duplicate names anywhere are refused.
func validateRunStartInput(raw []byte) error {
	if err := argumentdigest.ValidateNetworkObject(raw); err != nil {
		return bad("invalid run input")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return bad("invalid run input")
	}
	for _, name := range []string{"project", "path", "task", "client", "project_id", "worker_limit", "title", "test_command", "idempotency_key"} {
		count := 0
		for key := range fields {
			if strings.EqualFold(key, name) {
				count++
			}
		}
		if count > 1 {
			return bad("invalid run input")
		}
	}
	return nil
}

// validatedRunStart runs after route admission and before tool synchronization
// and hooks, then passes the exact original bytes to both hooks and handler.
func validatedRunStart(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			respondError(w, bad("request exceeds size limit or could not be read"))
			return
		}
		if err := validateRunStartInput(raw); err != nil {
			respondError(w, err)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		next(w, r)
	}
}

// runStartHookSubject is what a run.start hook sees: the project, the
// harness and the task.
func (s *service) runStartHookSubject(_ *http.Request, body []byte) (HookSubject, bool) {
	if validateRunStartInput(body) != nil {
		return HookSubject{}, false
	}
	var in struct {
		Path, Task, Client string
		ProjectID          string `json:"project_id,omitempty"`
	}
	if json.Unmarshal(body, &in) != nil {
		return HookSubject{}, false
	}
	if in.ProjectID != "" {
		s.mu.Lock()
		if project := s.projectByID(in.ProjectID); project != nil {
			if !utf8.ValidString(project.Path) {
				s.mu.Unlock()
				return HookSubject{}, false
			}
			if in.Path == "" {
				in.Path = project.Path
			}
		}
		s.mu.Unlock()
	}
	if !utf8.ValidString(in.Path) {
		return HookSubject{}, false
	}
	if in.Client == "" {
		in.Client = "claude"
	}
	return HookSubject{ProjectPath: filepath.Clean(in.Path), Client: in.Client, Task: hookText(in.Task)}, true
}

func (s *service) createRun(req *http.Request, actor string) (outcome, error) {
	raw, _ := req.Context().Value(bodyKey{}).([]byte)
	if err := validateRunStartInput(raw); err != nil {
		return outcome{}, err
	}
	var in struct {
		Project, Path, Task, Client string
		ProjectID                   string   `json:"project_id,omitempty"`
		WorkerLimit                 int      `json:"worker_limit"`
		Title                       string   `json:"title,omitempty"`
		TestCommand                 []string `json:"test_command,omitempty"`
	}
	if err := decode(req, &in); err != nil {
		return outcome{}, err
	}
	var selected *Project
	if in.ProjectID != "" {
		selected = s.projectByID(in.ProjectID)
		if selected == nil {
			return outcome{}, missing("project")
		}
		if !utf8.ValidString(selected.Path) {
			return outcome{}, bad("project path is not valid UTF-8")
		}
		if in.Path == "" {
			in.Path = selected.Path
		}
	}
	if !utf8.ValidString(in.Path) {
		return outcome{}, bad("project path is not valid UTF-8")
	}
	if strings.TrimSpace(in.Task) == "" || !filepath.IsAbs(in.Path) {
		return outcome{}, bad("task and absolute project path are required")
	}
	if in.WorkerLimit == 0 {
		in.WorkerLimit = defaultWorkerLimit
	}
	if in.WorkerLimit < 1 || in.WorkerLimit > defaultWorkerLimit {
		return outcome{}, bad("worker_limit must be between 1 and 10")
	}
	if len(in.TestCommand) > 0 && strings.TrimSpace(in.TestCommand[0]) == "" {
		return outcome{}, bad("test_command requires an executable as its first argument")
	}
	in.Path = filepath.Clean(in.Path)
	key, intent, target, err := s.receipt(req, actor, in)
	if err != nil {
		return outcome{}, err
	}
	if target != "" {
		return read(s.run(target)), nil
	}
	if in.Project == "" {
		if selected != nil && selected.Name != "" {
			in.Project = selected.Name
		} else {
			in.Project = filepath.Base(in.Path)
		}
	}
	if in.Client == "" {
		in.Client = "claude"
	}
	prepared, err := s.prepareLaunch(req.Context(), launchPrerequisites{client: in.Client, path: in.Path})
	if err != nil {
		return outcome{}, err
	}
	if !utf8.ValidString(prepared.projectPath) {
		return outcome{}, bad("resolved project path is not valid UTF-8")
	}
	if selected != nil && prepared.projectPath != selected.Path {
		return outcome{}, conflict("directory does not match the selected project")
	}
	project := selected
	if project == nil {
		project, _ = s.ensureProject(prepared.projectPath, in.Project)
	}
	title := displayTitle(in.Title)
	if title == "" {
		title = displayTitle(in.Task)
	}
	r := &Run{
		ID: randomID("r-"), Project: in.Project, ProjectID: project.ID, Path: in.Path, Task: in.Task, Client: in.Client,
		Title: title, CreatedAt: timestamp(), Branch: prepared.branch,
		Status: "running", WorkerLimit: in.WorkerLimit, Requests: []*Question{}, TestCommand: in.TestCommand,
	}
	w, spec := s.newWorker(r, randomID("w-"), "Coordinator", in.Task, "", "coordinator", r.Client, "localhost", r.Path)
	r.CoordinatorID = w.ID
	s.agentsState().Runs = append(s.agentsState().Runs, r)
	s.remember(key, intent, r.ID)
	return outcome{body: r, code: 201, mutated: true, after: func() { s.launch(spec) }, commit: func() { s.tools.pin(w.ID) }}, nil
}

func (s *service) delegate(req *http.Request, actor string) (outcome, error) {
	r := s.run(req.PathValue("run"))
	if r == nil {
		return outcome{}, missing("run")
	}
	var in struct {
		Name, Task string
		ParentID   string `json:"parent_id"`
		Client     string `json:"client,omitempty"`
		Host       string `json:"host,omitempty"`
		Kind       string `json:"kind,omitempty"`
	}
	if err := decode(req, &in); err != nil {
		return outcome{}, err
	}
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.Task) == "" {
		return outcome{}, bad("worker name and task are required")
	}
	if in.Kind != "" && in.Kind != "research" && in.Kind != "review" && in.Kind != "coding" {
		return outcome{}, bad("worker kind must be research, review, or coding")
	}
	if in.ParentID == "" {
		in.ParentID = actor
		if actor == "" {
			in.ParentID = r.CoordinatorID
		}
	}
	pr, p := s.worker(in.ParentID)
	if p == nil || pr != r || (actor != "" && actor != p.ID) {
		return outcome{}, denied()
	}
	key, intent, target, err := s.receipt(req, actor, in)
	if err != nil {
		return outcome{}, err
	}
	if target != "" {
		_, w := s.worker(target)
		return read(w), nil
	}
	if r.Status != "running" || p.State == "stopping" || ended(p.State) {
		return outcome{}, conflict("run or assigning parent is no longer active")
	}
	if r.activeWorkers() >= r.WorkerLimit {
		return outcome{}, conflict(fmt.Sprintf("run has reached its %d-worker limit", r.WorkerLimit))
	}
	client := strings.TrimSpace(in.Client)
	if client == "" {
		client = r.Client
	}
	host := strings.TrimSpace(in.Host)
	if host == "" {
		host = "localhost"
	}
	prepared, err := s.prepareLaunch(req.Context(), launchPrerequisites{
		client: client, path: r.Path, host: host, kind: in.Kind, agent: actor != "",
	})
	if err != nil {
		return outcome{}, err
	}
	w, spec := s.newWorker(r, prepared.id, in.Name, in.Task, p.ID, "worker", client, host, prepared.checkout)
	if prepared.isolated != nil {
		w.Branch, w.Coding, spec.CodingSource = prepared.isolated.Branch, prepared.isolated, prepared.source
	}
	s.remember(key, intent, w.ID)
	return outcome{body: w, code: 201, mutated: true, after: func() { s.launch(spec) }}, nil
}

// protectedAuthorizationHeaderValid refuses ambiguous or noncanonical
// programmatic header maps. Go's HTTP server canonicalizes field names on
// the wire, but an in-process caller can construct http.Header directly.
func protectedAuthorizationHeaderValid(headers http.Header) bool {
	for name, values := range headers {
		if !strings.EqualFold(name, "Authorization") {
			continue
		}
		if name != "Authorization" || len(values) != 1 || strings.Contains(values[0], ",") {
			return false
		}
	}
	return true
}

type protectedDelegationAuthKey struct{}

// Keep only a fingerprint of the credential in the request context. This
// binds the preflight identity to dispatch; it does not grant authority.
type protectedDelegationAuth struct {
	actor             string
	credentialPresent bool
	credentialDigest  string
}

// The caller must first validate the header's canonical name and value count.
func protectedDelegationAuthFor(headers http.Header, actor string) protectedDelegationAuth {
	auth := protectedDelegationAuth{actor: actor}
	if values, present := headers["Authorization"]; present {
		auth.credentialPresent = true
		auth.credentialDigest = digest(values[0])
	}
	return auth
}

// protectedDelegateHandler checks worker run scope before reading a request
// body. Dispatch authenticates and checks the relationship again after the
// bounded read; the service lock is never held while reading client input.
func (s *service) protectedDelegateHandler() http.HandlerFunc {
	next := s.handleJSON(func(req *http.Request, actor string) (outcome, error) {
		if !protectedAuthorizationHeaderValid(req.Header) {
			return outcome{}, &apiError{http.StatusUnauthorized, "invalid worker credential"}
		}
		preflight, ok := req.Context().Value(protectedDelegationAuthKey{}).(protectedDelegationAuth)
		if !ok || preflight != protectedDelegationAuthFor(req.Header, actor) {
			return outcome{}, &apiError{http.StatusUnauthorized, "invalid worker credential"}
		}
		return s.protectedDelegate(req, actor)
	})
	return func(w http.ResponseWriter, req *http.Request) {
		if !protectedAuthorizationHeaderValid(req.Header) {
			respondError(w, &apiError{http.StatusUnauthorized, "invalid worker credential"})
			return
		}
		s.mu.Lock()
		actor, err := s.requestActor(req)
		var preflight protectedDelegationAuth
		if err == nil && actor != "" {
			actorRun, _ := s.worker(actor)
			if actorRun == nil || actorRun.ID != req.PathValue("run") {
				err = denied()
			}
		}
		if err == nil {
			preflight = protectedDelegationAuthFor(req.Header, actor)
		}
		s.mu.Unlock()
		if err != nil {
			respondError(w, err)
			return
		}
		next(w, req.WithContext(context.WithValue(req.Context(), protectedDelegationAuthKey{}, preflight)))
	}
}

// protectedDelegate refuses this versioned operation until protected execution
// has verified authority, placement and worker isolation. It deliberately does
// not look up receipts, mutate state, launch a worker or invoke v1 delegation.
func (s *service) protectedDelegate(req *http.Request, actor string) (outcome, error) {
	// Recheck at dispatch as well as before body I/O. Never reinterpret an
	// ambiguous or noncanonical credential header as an owner request.
	if !protectedAuthorizationHeaderValid(req.Header) {
		return outcome{}, &apiError{http.StatusUnauthorized, "invalid worker credential"}
	}
	var r *Run
	if actor != "" {
		// Avoid looking up or revealing the existence of another run.
		r, _ = s.worker(actor)
		if r == nil || r.ID != req.PathValue("run") {
			return outcome{}, denied()
		}
	} else {
		r = s.run(req.PathValue("run"))
		if r == nil {
			return outcome{}, missing("run")
		}
	}
	raw, _ := req.Context().Value(bodyKey{}).([]byte)
	// ValidateNetworkObject rejects malformed Unicode and duplicate decoded
	// keys. The bounded route reads at most 1 MiB; accepted fields below are
	// all strings, so there is no nested value or large object-key set.
	if err := argumentdigest.ValidateNetworkObject(raw); err != nil {
		return outcome{}, bad("expected a valid protected delegation object")
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return outcome{}, bad("expected a valid protected delegation object")
	}
	allowed := map[string]bool{"name": true, "task": true, "parent_id": true, "client": true, "host": true, "kind": true, "idempotency_key": true}
	values := make(map[string]string, len(members))
	for key, value := range members {
		if !allowed[key] || len(value) == 0 || value[0] != '"' {
			return outcome{}, bad("invalid protected delegation field")
		}
		var text string
		if err := json.Unmarshal(value, &text); err != nil {
			return outcome{}, bad("invalid protected delegation field")
		}
		values[key] = text
	}
	if strings.TrimSpace(values["name"]) == "" || strings.TrimSpace(values["task"]) == "" {
		return outcome{}, bad("worker name and task are required")
	}
	kind := values["kind"]
	if kind != "" && kind != "research" && kind != "review" && kind != "coding" {
		return outcome{}, bad("worker kind must be research, review, or coding")
	}
	headerValues := req.Header.Values("Idempotency-Key")
	// A comma in this header is rejected, including a single value, because
	// an intermediary may have combined multiple instances with commas. The
	// JSON body value remains opaque and can contain commas.
	if len(headerValues) > 1 || len(headerValues) == 1 && strings.Contains(headerValues[0], ",") {
		return outcome{}, bad("ambiguous idempotency key header")
	}
	headerKey, bodyKey := req.Header.Get("Idempotency-Key"), values["idempotency_key"]
	if headerKey != "" && bodyKey != "" && headerKey != bodyKey {
		return outcome{}, bad("conflicting idempotency keys")
	}
	if headerKey == "" {
		headerKey = bodyKey
	}
	if len(headerKey) > 256 {
		return outcome{}, bad("Idempotency-Key exceeds 256 bytes")
	}
	parentID := values["parent_id"]
	if parentID == "" {
		parentID = actor
		if actor == "" {
			parentID = r.CoordinatorID
		}
	}
	parentRun, parent := s.worker(parentID)
	if parent == nil || parentRun != r || (actor != "" && actor != parent.ID) {
		return outcome{}, denied()
	}
	if r.Status != "running" || parent.State == "stopping" || ended(parent.State) {
		return outcome{}, conflict("run or assigning parent is no longer active")
	}
	return outcome{}, &apiError{http.StatusServiceUnavailable, "protected execution is unavailable"}
}

func (s *service) output(req *http.Request, actor string) (outcome, error) {
	_, w, err := s.own(req, actor)
	if err != nil {
		return outcome{}, err
	}
	var in workerOutput
	if err := decode(req, &in); err != nil {
		return outcome{}, err
	}
	if len(in.Events) > 24 {
		return outcome{}, bad("too many console events")
	}
	if !in.ClaudeProgress.valid() {
		return outcome{}, bad("invalid Claude progress observation")
	}
	for i := range in.Events {
		event := &in.Events[i]
		if !event.ACP.Valid() {
			return outcome{}, bad("invalid ACP activity")
		}
		if !event.validTextStream() {
			return outcome{}, bad("invalid console text stream")
		}
		if len(event.Text) > 17<<10 || len(event.ToolID) > 256 || len(event.Name) > 256 || len(event.Phase) > 64 {
			return outcome{}, bad("console event exceeds size limit")
		}
		if event.CommanderInput != "" {
			if len(event.CommanderInput) > 160 {
				return outcome{}, bad("invalid Commander tool correlation")
			}
			event.CommanderInput = CommanderToolInput(event.Name, json.RawMessage(event.CommanderInput))
		}
	}
	previous, replay, err := s.checkOutputBatch(req, w, &in)
	if err != nil {
		return outcome{}, err
	}
	ack := read(map[string]string{"id": w.ID})
	if replay {
		return ack, nil
	}
	restoreFromOutput := w.State == "unknown" && in.Text != "" && w.ProviderAvailability != providerChecking
	durable := w.NativeSession == nil || restoreFromOutput
	before := *w
	w.observeClaudeProgress(in.ClaudeProgress)
	inserted := 0
	if in.Batch > 1 && previous.Stream == "" {
		inserted = 1
		in.Events = append([]ConsoleEvent{{Kind: "output", Text: "Earlier runner output is unavailable after service restart."}}, in.Events...)
	}
	const maxOutput = 64 << 10
	if restoreFromOutput {
		w.State, w.Error = "working", ""
	}
	w.Output += in.Text
	if len(w.Output) > maxOutput {
		i := len(w.Output) - maxOutput
		for i < len(w.Output) && !utf8.RuneStart(w.Output[i]) {
			i++
		}
		w.Output = w.Output[i:]
	}
	if len(in.Events) > 0 {
		for _, event := range in.Events {
			w.observeTelemetry(event.ACP)
		}
		w.Console = appendConsoleEvents(w.Console, in.Events)
	}
	receipt := in.receipt(req)
	if durable {
		if w.NativeSession == nil && receipt.Stream != "" {
			if s.agentsState().OutputBatches == nil {
				s.agentsState().OutputBatches = make(map[string]outputReceipt)
			}
			s.agentsState().OutputBatches[w.ID] = receipt
		}
		if err := s.persist(); err != nil {
			*w = before
			if w.NativeSession == nil && receipt.Stream != "" {
				if previous.Stream == "" {
					delete(s.agentsState().OutputBatches, w.ID)
				} else {
					s.agentsState().OutputBatches[w.ID] = previous
				}
			}
			return outcome{}, fmt.Errorf("persist runner output: %w", err)
		}
	} else {
		s.notifyConsoleOutput(w, in.Text, in.Events)
	}
	state := s.agentsState()
	state.details.add(w.ID, state.details.prepare(in.Details, in.Events, inserted, lastSequence(w)))
	if w.NativeSession != nil && receipt.Stream != "" {
		if state.liveOutputBatches == nil {
			state.liveOutputBatches = make(map[string]outputReceipt)
		}
		state.liveOutputBatches[w.ID] = receipt
	}
	return ack, nil
}

func (s *service) workerState(req *http.Request, actor string) (outcome, error) {
	r, w, err := s.own(req, actor)
	if err != nil {
		return outcome{}, err
	}
	var in struct{ State, Error string }
	if err := decode(req, &in); err != nil {
		return outcome{}, err
	}
	switch in.State {
	case "working", "waiting", "idle", "completed", "failed":
	default:
		return outcome{}, bad("invalid worker state")
	}
	if w.ProviderAvailability == providerChecking {
		return outcome{}, conflict("the original Claude turn must be reconciled first")
	}
	if w.ProviderAvailability == providerReattaching {
		if in.State != "failed" {
			return outcome{}, conflict("reattachment must confirm the original provider session first")
		}
		failReattachment(r, w, in.Error)
		return changed(w), nil
	}
	if w.State == "disconnected" {
		return outcome{}, conflict("SSH worker disconnected; reconcile the original session first")
	}
	if ended(w.State) && w.State != in.State {
		return outcome{}, conflict("worker has already ended")
	}
	if w.ID == r.CoordinatorID && r.InitialWorkspaceHandoffID != "" {
		if in.State == "working" {
			if h := s.teamsState().WorkspaceHandoffs[r.InitialWorkspaceHandoffID]; h != nil && h.expiredBeforeClaim(time.Now()) {
				return s.expireWorkspaceHandoff(r, w, nil), nil
			}
			s.acceptWorkspaceHandoff(r.InitialWorkspaceHandoffID, w)
		} else if ended(in.State) {
			s.finishWorkspaceHandoff(req.Context(), r.InitialWorkspaceHandoffID, w, in.State, "")
			if in.State == "failed" && in.Error == hostkit.ChatProviderThrottled {
				if handoff := s.teamsState().WorkspaceHandoffs[r.InitialWorkspaceHandoffID]; handoff != nil && handoff.Worker == w.ID && handoff.ChatReply && handoff.State == "failed" {
					handoff.Failure = hostkit.ChatProviderThrottled
				}
			}

			if in.State == "failed" {
				s.failWorkspaceHandoff(r.InitialWorkspaceHandoffID, w, "coordinator_failed")
			}
		}
	}
	w.State, w.Error = in.State, in.Error
	if ended(in.State) {
		r.cancelQuestions(w.ID)
		s.retireProviderPermissions(r, w.ID)
	}
	r.refreshOutcome()
	return changed(map[string]string{"id": w.ID, "state": w.State}), nil
}
func (s *service) workerResult(req *http.Request, actor string) (outcome, error) {
	_, w, err := s.own(req, actor)
	if err != nil {
		return outcome{}, err
	}
	var in struct {
		Result   string
		Revision string       `json:"revision,omitempty"`
		Tests    []CodingTest `json:"tests,omitempty"`
	}
	if err := decode(req, &in); err != nil {
		return outcome{}, err
	}
	if strings.TrimSpace(in.Result) == "" {
		return outcome{}, bad("result is required")
	}
	if in.Revision != "" {
		if w.Coding == nil {
			return outcome{}, conflict("worker has no assigned coding worktree")
		}
		if err := worktrees.VerifyRevision(req.Context(), *w.Coding, in.Revision); err != nil {
			return outcome{}, conflict(err.Error())
		}
		w.Handoff = &CodingHandoff{Revision: in.Revision, Findings: in.Result, Tests: in.Tests}
	}
	w.Result = in.Result
	return changed(map[string]string{"id": w.ID, "result": w.Result}), nil
}
func (s *service) stopRun(req *http.Request, actor string) (outcome, error) {
	r := s.run(req.PathValue("run"))
	if r == nil {
		return outcome{}, missing("run")
	}
	if r.Status == "stopped" || r.Status == "completed" {
		return read(r), nil
	}
	r.Status = "stopping"
	r.cancelQuestions("")
	var owned []string
	for _, w := range r.Workers {
		if w.State == "stopped" {
			continue
		}
		owned = append(owned, w.ID)
		w.State = "stopping"
		s.stopWorkerInbox(r, w)
	}
	return outcome{body: r, code: 200, mutated: true, after: func() { s.stop(r.ID, owned) }}, nil
}

func (r *Run) refreshOutcome() {
	if r.Status != "running" {
		return
	}
	allEnded, failed := true, false
	for _, w := range r.Workers {
		if w.State == "failed" {
			failed = true
			if w.ID == r.CoordinatorID {
				r.Status = "failed"
				return
			}
		}
		// A completed turn can still receive input through its developer-held
		// session. Handback re-evaluates the run after releasing that lease.
		heldBetweenTurns := w.State == "completed" && w.Control != nil && w.Control.Held
		if !ended(w.State) || heldBetweenTurns || (w.Control != nil && w.Control.next() != nil) {
			allEnded = false
		}
	}
	if allEnded {
		r.Status = "completed"
		if failed {
			r.Status = "failed"
		}
	}
}

func (s *service) newWorker(r *Run, id, name, task, parent, role, client, host, checkout string) (*Worker, LaunchSpec) {
	w := &Worker{
		ID: id, RunID: r.ID, Name: name, Task: task, ParentID: parent,
		Role: role, State: "starting", Host: host, Worktree: checkout,
		Client: client, CreatedAt: timestamp(),
	}
	if host == "localhost" {
		w.Branch = r.Branch
	}
	token := randomID("") + randomID("")
	s.credentials.Tokens[digest(token)] = w.ID
	r.Workers = append(r.Workers, w)
	return w, LaunchSpec{ID: w.ID, RunID: r.ID, ParentID: parent, Name: name, Task: task, Role: role, Path: r.Path, Token: token, Client: client, Host: host, Worktree: checkout}
}

// A persisted reservation may have reached tmux even if the service exits before it
// records the outcome. Preserve that identity across restart and never relaunch blindly.
func (s *service) launch(spec LaunchSpec) {
	if s.agentsState().launcher == nil {
		return
	}
	s.agentsState().process.Lock()
	defer s.agentsState().process.Unlock()
	s.mu.Lock()
	r, w := s.worker(spec.ID)
	active := r != nil && r.Status == "running" && w.State == "starting"
	if r != nil && r.Status == "failed" && w.State == "starting" {
		w.State, w.Error = "failed", "Coordinator ended before this worker started."
		s.saveBackground()
	}
	s.mu.Unlock()
	if !active {
		return
	}
	if err := s.agentsState().launcher.Launch(context.Background(), spec); err != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		r, w = s.worker(spec.ID)
		if r != nil && r.Status == "running" && w.State == "starting" {
			if spec.Reattach != nil {
				failReattachment(r, w, err.Error())
			} else {
				w.State, w.Error = "failed", err.Error()
				if w.ID == r.CoordinatorID {
					s.failWorkspaceHandoff(r.InitialWorkspaceHandoffID, w, "coordinator_launch_failed")
				}
				r.cancelQuestions(w.ID)
				r.refreshOutcome()
			}
			s.saveBackground()
		}
	}
}

func (s *service) stop(runID string, workers []string) {
	if s.agentsState().launcher == nil {
		return
	}
	s.agentsState().process.Lock()
	defer s.agentsState().process.Unlock()
	for _, id := range workers {
		if err := s.agentsState().launcher.Stop(context.Background(), id); err != nil {
			s.mu.Lock()
			_, w := s.worker(id)
			w.Error = err.Error()
			s.saveBackground()
			s.mu.Unlock()
			continue
		}
		s.mu.Lock()
		_, w := s.worker(id)
		w.State, w.Error = "stopped", ""
		s.saveBackground()
		s.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.run(runID)
	for _, w := range r.Workers {
		if w.State == "stopping" {
			return
		}
	}
	r.Status = "stopped"
	s.saveBackground()
}
