package service

import (
	"agentcommander.network/hostkit"

	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"agentcommander/internal/worktrees"
)

// The Agents system plugin's run and worker endpoints: runs, delegation,
// runner output, worker state and results, and stopping a run; and the run
// lifecycle behind them: a run's outcome, a new worker, launch and stop.
// They moved here unchanged from the service API core (api.go) and the state
// store (store.go); agents_plugin.go registers their routes.

func (s *service) listRuns(_ *http.Request, actor string) (outcome, error) {
	runs := []*Run{}
	for _, r := range s.state.Runs {
		if s.canRead(actor, r) {
			runs = append(runs, r)
		}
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

// runStartHookSubject is what a run.start hook sees: the project, the
// harness and the task.
func (s *service) runStartHookSubject(_ *http.Request, body []byte) (HookSubject, bool) {
	var in struct {
		Path, Task, Client string
		ProjectID          string `json:"project_id,omitempty"`
	}
	if json.Unmarshal(body, &in) != nil {
		return HookSubject{}, false
	}
	if in.Path == "" && in.ProjectID != "" {
		s.mu.Lock()
		if project := s.projectByID(in.ProjectID); project != nil {
			in.Path = project.Path
		}
		s.mu.Unlock()
	}
	if in.Client == "" {
		in.Client = "claude"
	}
	return HookSubject{ProjectPath: filepath.Clean(in.Path), Client: in.Client, Task: hookText(in.Task)}, true
}

func (s *service) createRun(req *http.Request, actor string) (outcome, error) {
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
		if in.Path == "" {
			in.Path = selected.Path
		}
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
		in.Project = filepath.Base(in.Path)
	}
	if in.Client == "" {
		in.Client = "claude"
	}
	prepared, err := s.prepareLaunch(req.Context(), launchPrerequisites{client: in.Client, path: in.Path})
	if err != nil {
		return outcome{}, err
	}
	if selected != nil && prepared.projectPath != selected.Path {
		return outcome{}, conflict("directory does not match the selected project")
	}
	project, _ := s.ensureProject(prepared.projectPath, in.Project)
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
	s.state.Runs = append(s.state.Runs, r)
	s.remember(key, intent, r.ID)
	return outcome{r, 201, true, func() { s.launch(spec) }}, nil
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
	return outcome{w, 201, true, func() { s.launch(spec) }}, nil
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
			if s.state.OutputBatches == nil {
				s.state.OutputBatches = make(map[string]outputReceipt)
			}
			s.state.OutputBatches[w.ID] = receipt
		}
		if err := s.persist(); err != nil {
			*w = before
			if w.NativeSession == nil && receipt.Stream != "" {
				if previous.Stream == "" {
					delete(s.state.OutputBatches, w.ID)
				} else {
					s.state.OutputBatches[w.ID] = previous
				}
			}
			return outcome{}, fmt.Errorf("persist runner output: %w", err)
		}
	} else {
		s.notifyConsoleOutput(w, in.Text, in.Events)
	}
	s.details.add(w.ID, s.details.prepare(in.Details, in.Events, inserted, lastSequence(w)))
	if w.NativeSession != nil && receipt.Stream != "" {
		if s.liveOutputBatches == nil {
			s.liveOutputBatches = make(map[string]outputReceipt)
		}
		s.liveOutputBatches[w.ID] = receipt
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
			if h := s.state.WorkspaceHandoffs[r.InitialWorkspaceHandoffID]; h != nil && h.expiredBeforeClaim(time.Now()) {
				return s.expireWorkspaceHandoff(r, w, nil), nil
			}
			s.acceptWorkspaceHandoff(r.InitialWorkspaceHandoffID, w)
		} else if ended(in.State) {
			s.finishWorkspaceHandoff(req.Context(), r.InitialWorkspaceHandoffID, w, in.State, "")
			if in.State == "failed" && in.Error == hostkit.ChatProviderThrottled {
				if handoff := s.state.WorkspaceHandoffs[r.InitialWorkspaceHandoffID]; handoff != nil && handoff.Worker == w.ID && handoff.ChatReply && handoff.State == "failed" {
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
	return outcome{r, 200, true, func() { s.stop(r.ID, owned) }}, nil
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
	s.state.Tokens[digest(token)] = w.ID
	r.Workers = append(r.Workers, w)
	if role == "coordinator" {
		s.tools.pin(w.ID)
	}
	return w, LaunchSpec{ID: w.ID, RunID: r.ID, ParentID: parent, Name: name, Task: task, Role: role, Path: r.Path, Token: token, Client: client, Host: host, Worktree: checkout}
}

// A persisted reservation may have reached tmux even if the service exits before it
// records the outcome. Preserve that identity across restart and never relaunch blindly.
func (s *service) launch(spec LaunchSpec) {
	if s.launcher == nil {
		return
	}
	s.process.Lock()
	defer s.process.Unlock()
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
	if err := s.launcher.Launch(context.Background(), spec); err != nil {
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
	if s.launcher == nil {
		return
	}
	s.process.Lock()
	defer s.process.Unlock()
	for _, id := range workers {
		if err := s.launcher.Stop(context.Background(), id); err != nil {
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
