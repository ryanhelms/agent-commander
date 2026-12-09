package service

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
)

// The Needs you plugin's question endpoints: a worker asks, the owner or a
// supervisor replies, and a pending question can be read or withdrawn. They
// moved out of the service API core unchanged.

type Question struct {
	ID       string           `json:"id"`
	WorkerID string           `json:"worker_id"`
	Question string           `json:"question"`
	Status   string           `json:"status"`
	Answer   string           `json:"answer"`
	Delivery string           `json:"delivery,omitempty"`
	Choices  []QuestionChoice `json:"choices,omitempty"`
	// The normalized console tool ID supplied by this provider permission.
	ProviderToolCallID string `json:"provider_tool_call_id,omitempty"`
	// The exact plan Markdown hash from this permission, if the provider supplied a plan.
	ProviderPlanDigest string `json:"provider_plan_digest,omitempty"`
	// Kind is absent for a question or a provider permission, and
	// tool_approval for a write tool call waiting for the local owner.
	Kind string `json:"kind,omitempty"`
	// ToolCall is the exact call a tool_approval request approves.
	ToolCall *ToolCallApproval `json:"tool_call,omitempty"`
}

func (s *service) question(id string) (*Run, *Question) {
	for _, r := range s.agentsState().Runs {
		for _, q := range r.Requests {
			if id == q.ID {
				return r, q
			}
		}
	}
	return nil, nil
}

// Any coordinator failure ends delegation immediately. Already-running children
// may still publish their output and final result until the user stops the run.
func (r *Run) cancelQuestions(workerID string) {
	for _, q := range r.Requests {
		if q.Status == "pending" && (workerID == "" || q.WorkerID == workerID) {
			q.Status = "cancelled"
		}
	}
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
		ProviderPlanDigest string           `json:"provider_plan_digest,omitempty"`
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
	if in.ProviderPlanDigest != "" && !validProviderPlanDigest(in.ProviderPlanDigest) {
		return outcome{}, bad("invalid provider plan digest")
	}
	// Rendering metadata is absent from the receipt so existing receipts
	// keep their identity. A learned digest is immutable on that question.
	receiptInput := in
	receiptInput.ProviderPlanDigest = ""
	receiptInput.Choices = slices.Clone(in.Choices)
	for i := range in.Choices {
		receiptInput.Choices[i].Kind = ""
		in.Choices[i].Kind = PermissionChoiceKind(in.Choices[i].Kind)
	}
	key, intent, target, err := s.receipt(req, actor, receiptInput)
	if err != nil {
		return outcome{}, err
	}
	if target != "" {
		_, q := s.question(target)
		if q != nil && q.ProviderPlanDigest != "" && q.ProviderPlanDigest != in.ProviderPlanDigest {
			return outcome{}, conflict("provider plan changed for this permission")
		}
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
		if w.NativeSession != nil && q.ProviderToolCallID != "" {
			q.ProviderPlanDigest = in.ProviderPlanDigest
		}
		if s.needsYouState().Permissions == nil {
			s.needsYouState().Permissions = make(map[string]providerPermission)
		}
		s.needsYouState().Permissions[q.ID] = providerPermission{Turn: in.ProviderTurn, Request: in.ProviderRequest}
	}
	r.Requests = append(r.Requests, q)
	s.remember(key, intent, q.ID)
	return outcome{body: q, code: 201, mutated: true}, nil
}

func validProviderPlanDigest(value string) bool {
	if len(value) != hex.EncodedLen(sha256.Size) || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func (s *service) getQuestion(req *http.Request, actor string) (outcome, error) {
	_, q := s.question(req.PathValue("qid"))
	if q == nil || q.WorkerID != req.PathValue("worker") {
		return outcome{}, missing("question")
	}
	if actor != "" && actor != q.WorkerID {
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
	if _, providerPermission := s.needsYouState().Permissions[q.ID]; providerPermission || len(q.Choices) != 0 {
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
	if actor != "" && (actor == w.ID || (actor != r.CoordinatorID && actor != w.ParentID) || !s.workerActorMayControl(r, actor)) {
		return outcome{}, denied()
	}
	// Only the local owner approves a write tool call.
	if err := s.checkToolApprovalReply(req, actor, q); err != nil {
		return outcome{}, err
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
		s.needsYouState().Permissions[q.ID].Turn == ACPSessionPermissionScope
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
