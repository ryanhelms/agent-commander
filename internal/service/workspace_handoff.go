package service

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agentcommander.network/hostkit"
)

var (
	workspaceHandoffID   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]{0,127}$`)
	workspaceHandoffHead = regexp.MustCompile(`^[a-f0-9]{40}$`)
)

const workspaceHandoffTextLimit = 116 << 10

// ManagedChatReplyMaxBytes leaves enough room for even a fully escaped
// reply inside the device helper's bounded workspace-handoff response.
const ManagedChatReplyMaxBytes = hostkit.ManagedChatReplyMaxBytes

type workspaceHandoffInput struct {
	Workspace    string    `json:"workspace"`
	Anchor       string    `json:"anchor"`
	Title        string    `json:"title"`
	Text         string    `json:"text"`
	AutoStart    bool      `json:"autoStart"`
	ManualStart  bool      `json:"manualStart,omitempty"`
	CaptureReply bool      `json:"captureReply,omitempty"`
	ChatReply    bool      `json:"chatReply,omitempty"`
	ChatClient   string    `json:"chatClient,omitempty"`
	ExpectedHead string    `json:"expectedHead,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt"`
}

// workspaceHandoff records the local execution binding once. The device
// separately owns its durable inbox and the sender's delivery receipt.
type workspaceHandoff struct {
	Intent       string    `json:"intent"`
	ExpectedHead string    `json:"expectedHead,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt"`
	ManualStart  bool      `json:"manualStart,omitempty"`
	CaptureReply bool      `json:"captureReply,omitempty"`
	ChatReply    bool      `json:"chatReply,omitempty"`
	workspaceHandoffStatus
}

type workspaceHandoffStatus struct {
	Run        string `json:"run"`
	Worker     string `json:"worker"`
	Operation  string `json:"operation,omitempty"`
	State      string `json:"state"`
	AcceptedAt string `json:"acceptedAt,omitempty"`
	VerifiedAt string `json:"verifiedAt,omitempty"`
	Head       string `json:"head,omitempty"`
	Failure    string `json:"failure,omitempty"`
	Reply      string `json:"reply,omitempty"`
}

func (s *service) workspaceHandoffView(record *workspaceHandoff) workspaceHandoffStatus {
	view := record.workspaceHandoffStatus
	if view.State != "queued" && view.State != "accepted" {
		return view
	}
	if record.expiredBeforeClaim(time.Now()) {
		view.State, view.Failure = "failed", "handoff_expired"
		return view
	}
	run, worker := s.worker(view.Worker)
	if run == nil || run.ID != view.Run {
		view.State, view.Failure = "failed", "coordinator_unavailable"
		return view
	}
	if view.Operation != "" && worker.Control != nil {
		if message := worker.Control.message(view.Operation); message != nil && message.Status == "cancelled" {
			view.State, view.Failure = "failed", "coordinator_turn_cancelled"
			return view
		}
	}
	if run.Status == "failed" || worker.State == "failed" {
		view.State, view.Failure = "failed", "coordinator_failed"
	} else if run.Status == "stopping" || run.Status == "stopped" || worker.State == "stopped" {
		view.State, view.Failure = "failed", "coordinator_stopped"
	} else if worker.ProviderAvailability == providerExited || worker.State == "disconnected" {
		view.State, view.Failure = "failed", "provider_unavailable"
	}
	return view
}

func (s *service) getWorkspaceHandoff(req *http.Request, actor string) (outcome, error) {
	record := s.teamsState().WorkspaceHandoffs[req.PathValue("handoff")]
	if record == nil {
		return outcome{}, missing("workspace handoff")
	}
	return read(s.workspaceHandoffView(record)), nil
}

// handoffHookSubject is what a handoff hook sees: the hand-off, its
// workspace, the anchor run's checkout, and the title and text. A hand-off
// already reserved under this ID is a replay, so it skips the hooks.
func (s *service) handoffHookSubject(req *http.Request, body []byte) (HookSubject, bool) {
	var in workspaceHandoffInput
	if json.Unmarshal(body, &in) != nil || in.ChatReply || in.ChatClient != "" {
		// Reply-only messages are untrusted text, with no project hooks or tools.
		return HookSubject{}, false
	}
	id := req.PathValue("handoff")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.teamsState().WorkspaceHandoffs[id] != nil {
		return HookSubject{}, false
	}
	subject := HookSubject{HandoffID: id, Workspace: in.Workspace, RunID: in.Anchor, Title: hookText(in.Title), Text: hookText(in.Text)}
	if anchor := s.run(in.Anchor); anchor != nil {
		subject.ProjectPath = anchor.Path
	}
	return subject, true
}

func (s *service) postWorkspaceHandoff(req *http.Request, actor string) (outcome, error) {
	id := req.PathValue("handoff")
	var in workspaceHandoffInput
	if err := decode(req, &in); err != nil {
		return outcome{}, err
	}
	directChat := in.ChatClient != ""
	if !workspaceHandoffID.MatchString(id) || !workspaceHandoffID.MatchString(in.Workspace) ||
		(!directChat && !workspaceHandoffID.MatchString(in.Anchor)) || strings.TrimSpace(in.Title) == "" || len(in.Title) > 200 ||
		strings.TrimSpace(in.Text) == "" || len(in.Text) > workspaceHandoffTextLimit || in.ExpiresAt.IsZero() ||
		(in.ExpectedHead != "" && !workspaceHandoffHead.MatchString(in.ExpectedHead)) {
		return outcome{}, bad("invalid workspace handoff")
	}
	if directChat && (!in.ChatReply || !in.AutoStart || in.ManualStart || in.CaptureReply ||
		in.Anchor != "" || in.ExpectedHead != "" || !strings.HasPrefix(in.Workspace, "chat-") ||
		(in.ChatClient != "claude" && in.ChatClient != "codex")) {
		return outcome{}, bad("invalid provider-driven chat reply")
	}

	// The local startup decision is independent of the immutable handoff.
	intentInput := in
	intentInput.AutoStart = false
	intentInput.ManualStart = false
	intentInput.ExpiresAt = in.ExpiresAt.UTC()
	payload, _ := json.Marshal(intentInput)
	intent := digest(string(payload))
	if existing := s.teamsState().WorkspaceHandoffs[id]; existing != nil {
		if existing.Intent != intent {
			return outcome{}, conflict("workspace handoff ID is already reserved for a different request")
		}
		return read(s.workspaceHandoffView(existing)), nil
	}

	if !in.ExpiresAt.After(time.Now()) {
		return outcome{}, conflict("workspace handoff expired before reservation")
	}

	var anchor *Run
	if directChat {
		// The launcher needs an existing directory for the runner. The
		// reply-only provider itself starts in a separate temporary directory.
		dir, err := filepath.Abs(filepath.Join(filepath.Dir(s.path), "chat-replies"))
		if err != nil {
			return outcome{}, err
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return outcome{}, err
		}
		anchor = &Run{Project: "AC Chat", Path: dir, Client: in.ChatClient}
	} else {
		anchor = s.run(in.Anchor)
		if anchor == nil {
			return outcome{}, missing("workspace anchor run")
		}
		if anchor.WorkspaceHandoffDestination != "" && anchor.WorkspaceHandoffDestination != in.Workspace {
			return outcome{}, conflict("workspace anchor is assigned to another inbox")
		}
	}
	if in.ChatReply && (!in.AutoStart || in.ExpectedHead != "" || (anchor.Client != "claude" && anchor.Client != "codex") || !strings.HasPrefix(in.Workspace, "chat-")) {
		return outcome{}, bad("invalid reply-only chat handoff")
	}
	var run *Run
	for i := len(s.agentsState().Runs) - 1; !in.ChatReply && i >= 0; i-- {
		r := s.agentsState().Runs[i]
		if r.ID != anchor.ID && (r.WorkspaceHandoffDestination != in.Workspace ||
			r.ProjectID != anchor.ProjectID || r.Path != anchor.Path || r.Client != anchor.Client) {
			continue
		}
		if r.ID != anchor.ID && !in.AutoStart && !in.ManualStart {
			if initial := s.teamsState().WorkspaceHandoffs[r.InitialWorkspaceHandoffID]; initial != nil && initial.ManualStart {
				continue
			}
		}
		if r.Status == "stopping" {
			return outcome{}, conflict("workspace coordinator is still stopping")
		}
		if r.Status == "running" {
			run = r
			break
		}
	}
	record := &workspaceHandoff{Intent: intent, ExpectedHead: in.ExpectedHead, ExpiresAt: in.ExpiresAt.UTC(), ManualStart: in.ManualStart, CaptureReply: in.CaptureReply, ChatReply: in.ChatReply}
	record.State = "queued"
	var effect, commit func()
	if run != nil {
		_, coordinator := s.worker(run.CoordinatorID)
		if coordinator == nil || coordinator.Role != "coordinator" || coordinator.Host != "localhost" ||
			!canFollowUp(run, coordinator) || coordinator.Control.Held ||
			(coordinator.State != "idle" && coordinator.State != "completed") ||
			coordinator.Control.ActiveTurnID != "" || coordinator.Control.hasProcessingMessage() {
			return outcome{}, conflict("workspace coordinator cannot accept a handoff right now")
		}
		if pending := coordinator.Control.next(); pending != nil {
			prior := s.teamsState().WorkspaceHandoffs[pending.WorkspaceHandoffID]
			if prior == nil || !prior.expiredBeforeClaim(time.Now()) {
				return outcome{}, conflict("workspace coordinator already has a queued turn")
			}
			s.retireExpiredWorkspaceTurn(run, coordinator, pending)
		}
		message := WorkerFollowUp{ID: randomID("m-"), Status: "queued", Text: in.Text,
			Generation: coordinator.Control.Generation, WorkspaceHandoffID: id}
		coordinator.Control.Messages = append(coordinator.Control.Messages, message)
		run.WorkspaceHandoffDestination = in.Workspace
		record.Run, record.Worker, record.Operation = run.ID, coordinator.ID, message.ID
	} else {
		if !in.AutoStart && !in.ManualStart {
			return outcome{body: map[string]string{
				"code": "workspace_auto_start_disabled", "error": "workspace coordinator auto-start is disabled",
			}, code: http.StatusConflict}, nil
		}
		launch := launchPrerequisites{path: anchor.Path, client: anchor.Client, chatReplyOnly: in.ChatReply}
		if directChat {
			// This directory is service-owned; do not probe it as a project.
			launch.host = "localhost"
		}
		prepared, err := s.prepareLaunch(req.Context(), launch)
		if err != nil {
			return outcome{}, err
		}
		run = &Run{ID: randomID("r-"), Project: anchor.Project, ProjectID: anchor.ProjectID, Path: anchor.Path, Task: in.Text,
			Client: anchor.Client, Title: displayTitle(in.Title), Branch: prepared.branch, CreatedAt: timestamp(),
			Status: "running", WorkerLimit: anchor.WorkerLimit, Requests: []*Question{},
			TestCommand: anchor.TestCommand, WorkspaceHandoffDestination: in.Workspace, InitialWorkspaceHandoffID: id}
		worker, spec := s.newWorker(run, randomID("w-"), "Coordinator", in.Text, "", "coordinator", run.Client, "localhost", run.Path)
		spec.WorkspaceCoordinator = !in.ChatReply
		spec.ChatReplyOnly = in.ChatReply
		run.CoordinatorID = worker.ID
		s.agentsState().Runs = append(s.agentsState().Runs, run)
		record.Run, record.Worker = run.ID, worker.ID
		effect = func() { s.launch(spec) }
		commit = func() { s.tools.pin(worker.ID) }
	}
	if s.teamsState().WorkspaceHandoffs == nil {
		s.teamsState().WorkspaceHandoffs = make(map[string]*workspaceHandoff)
	}
	s.teamsState().WorkspaceHandoffs[id] = record
	return outcome{body: record.workspaceHandoffStatus, code: http.StatusAccepted, mutated: true, after: effect, commit: commit}, nil
}

func (h *workspaceHandoff) expiredBeforeClaim(now time.Time) bool {
	return h.State == "queued" && !h.ExpiresAt.After(now)
}

func (s *service) failWorkspaceHandoff(id string, worker *Worker, failure string) {
	if h := s.teamsState().WorkspaceHandoffs[id]; h != nil && h.Worker == worker.ID &&
		(h.State == "queued" || h.State == "accepted") {
		h.State, h.Failure = "failed", failure
	}
}

func (s *service) retireExpiredWorkspaceTurn(run *Run, worker *Worker, pending *WorkerFollowUp) {
	pending.Status = "cancelled"
	s.markOperationEnd(run, worker, pending)
	s.failWorkspaceHandoff(pending.WorkspaceHandoffID, worker, "handoff_expired")
}

func (s *service) expireWorkspaceHandoff(run *Run, worker *Worker, pending *WorkerFollowUp) outcome {
	if pending != nil {
		s.retireExpiredWorkspaceTurn(run, worker, pending)
	} else {
		worker.State, worker.Error = "failed", "Workspace handoff expired before coordinator startup."
		s.failWorkspaceHandoff(run.InitialWorkspaceHandoffID, worker, "handoff_expired")
	}
	run.refreshOutcome()
	return outcome{body: map[string]string{"error": "workspace handoff expired before claim"}, code: http.StatusConflict, mutated: true}
}

func (s *service) acceptWorkspaceHandoff(id string, worker *Worker) {
	if h := s.teamsState().WorkspaceHandoffs[id]; h != nil && h.Worker == worker.ID && h.State == "queued" {
		h.State, h.AcceptedAt = "accepted", time.Now().UTC().Format(time.RFC3339Nano)
	}
}

func (s *service) finishWorkspaceHandoff(ctx context.Context, id string, worker *Worker, state, stopReason string) {
	h := s.teamsState().WorkspaceHandoffs[id]
	if h == nil || h.Worker != worker.ID || h.State != "accepted" {
		return
	}
	if state != "completed" || (stopReason != "" && stopReason != "end_turn") {
		h.State, h.Failure = "failed", "coordinator_turn_"+state
		if stopReason != "" {
			h.Failure = "coordinator_turn_" + stopReason
		}
		return
	}
	if h.ChatReply {
		reply := strings.TrimSpace(worker.Result)
		if reply == "" || len(reply) > ManagedChatReplyMaxBytes {
			h.State, h.Failure = "failed", "chat_reply_missing_or_too_large"
			return
		}
		h.State, h.Reply = "completed", reply
		return
	}
	if h.CaptureReply && strings.TrimSpace(worker.Result) == "pong" {
		h.Reply = "pong"
	}
	h.State = "unverified"
	h.Failure = "missing_evidence"
	if h.ExpectedHead == "" {
		return
	}
	// This proof covers the trusted checkout's HEAD at the exact turn end.
	// Commit authorship is outside the evidence contract.
	h.Head = workspaceHandoffCheckoutHead(ctx, worker.Worktree)
	if h.Head == h.ExpectedHead {
		h.State, h.VerifiedAt, h.Failure = "verified", time.Now().UTC().Format(time.RFC3339Nano), ""
	} else if h.Head != "" {
		h.Failure = "revision_mismatch"
	}
}

func workspaceHandoffCheckoutHead(ctx context.Context, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "HEAD")
	cmd.Dir = path
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
	cmd.WaitDelay = 100 * time.Millisecond
	result, err := cmd.Output()
	head := strings.TrimSpace(string(result))
	if err != nil || !workspaceHandoffHead.MatchString(head) {
		return ""
	}
	return head
}
