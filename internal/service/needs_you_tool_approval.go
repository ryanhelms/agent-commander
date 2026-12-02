package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"agentcommander/internal/hosted"
	"agentcommander/internal/toolregistry"
)

// The Needs you plugin's half of write tools (item 6.4). The tools point
// (scoped_tools.go) asks it through service.approveWrite, which
// registerNeedsYouRoutes sets. A coordinator's call to a write tool becomes a
// request in its run, which Needs you shows with two choices. The call's
// HTTP request stays open while it waits. Only the local owner's reply
// approves it, and only that open request runs the tool, once: a timeout,
// the caller leaving, a restart or any unknown state writes nothing.

const (
	// ToolApprovalKind is the Question kind of a write tool call waiting
	// for the local owner.
	ToolApprovalKind  = "tool_approval"
	toolApprovalAllow = "allow"
	toolApprovalDeny  = "deny"
)

// ToolCallApproval is the exact call a tool_approval request approves. The
// digest covers the run, worker, tool, version, project and arguments.
type ToolCallApproval struct {
	Tool         string                    `json:"tool"`
	Version      int                       `json:"version"`
	Description  string                    `json:"description"`
	Project      string                    `json:"project"`
	Arguments    json.RawMessage           `json:"arguments"`
	Digest       string                    `json:"digest"`
	Presentation *ToolApprovalPresentation `json:"presentation,omitempty"`
}

// toolApprovalWait bounds how long a write call waits for the owner. Tests
// shorten it.
var toolApprovalWait = 5 * time.Minute

// toolCallDigest binds an approval to one exact call.
func toolCallDigest(scope toolregistry.Scope, project string, d toolregistry.Descriptor, canonical []byte) string {
	return digest(strings.Join([]string{scope.RunID, scope.WorkerID, d.ID, fmt.Sprint(d.Version), project, string(canonical)}, "\x00"))
}

// awaitToolApproval records a tool_approval request for the call and waits
// for the owner's choice. It reports whether the owner allowed this exact
// call; otherwise the refusal says why. The request is consumed either way,
// so an approval runs the tool at most once.
func (s *service) awaitToolApproval(ctx context.Context, scope toolregistry.Scope, generation *toolGeneration, d toolregistry.Descriptor, args map[string]any) (bool, ToolRefusal) {
	project := scope.ProjectPath
	canonical, err := json.Marshal(args)
	if err != nil {
		return false, refusedBy("commander", "Commander could not record the call for approval.", "")
	}
	callDigest := toolCallDigest(scope, project, d, canonical)
	text := fmt.Sprintf("Allow %s (version %d) to write in %s?\n%s\nArguments: %s", d.ID, d.Version, project, d.Description, canonical)
	q := &Question{
		ID: randomID("q-"), WorkerID: scope.WorkerID, Status: "pending", Kind: ToolApprovalKind,
		Choices: []QuestionChoice{{ID: toolApprovalAllow, Label: "Allow this call"}, {ID: toolApprovalDeny, Label: "Refuse"}},
		ToolCall: &ToolCallApproval{
			Tool: d.ID, Version: d.Version, Description: d.Description, Project: project,
			Arguments: canonical, Digest: callDigest, Presentation: toolApprovalPresentation(generation, d),
		},
	}
	q.Question = text + "\nReply with one of the IDs in brackets.\nAllow this call [allow]\nRefuse [deny]"

	s.mu.Lock()
	state := s.needsYouState()
	run := s.run(scope.RunID)
	if run == nil {
		s.mu.Unlock()
		return false, refusedBy("cancelled", "The run ended before the call could be approved.", "")
	}
	run.Requests = append(run.Requests, q)
	if state.toolApprovals == nil {
		state.toolApprovals = map[string]string{}
	}
	state.toolApprovals[q.ID] = callDigest
	if err := s.persist(); err != nil {
		run.Requests = run.Requests[:len(run.Requests)-1]
		delete(state.toolApprovals, q.ID)
		s.mu.Unlock()
		return false, refusedBy("commander", "Commander could not record the approval request, so the call did not run.", "")
	}
	s.mu.Unlock()

	timer := time.NewTimer(toolApprovalWait)
	defer timer.Stop()
	ended := ""
	for ended == "" {
		s.mu.Lock()
		// Look the request up again each time: a failed persist restores a
		// fresh copy of the state.
		_, current := s.question(q.ID)
		if current == nil || current.Status != "pending" {
			s.mu.Unlock()
			break
		}
		if s.controlChanged == nil {
			s.controlChanged = make(chan struct{})
		}
		changed := s.controlChanged
		s.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			ended = "cancelled"
		case <-timer.C:
			ended = "expired"
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	delete(state.toolApprovals, q.ID)
	_, current := s.question(q.ID)
	if current == nil {
		return false, refusedBy("cancelled", "The approval request is gone, so the call did not run.", q.ID)
	}
	if current.Status == "pending" {
		current.Status = "cancelled"
		if err := s.persist(); err != nil {
			log.Printf("cannot persist the end of tool approval %s: %v", q.ID, err)
		}
		if ended == "expired" {
			return false, refusedBy("expired", fmt.Sprintf("Nobody answered within %s, so the call did not run.", toolApprovalWait), q.ID)
		}
		return false, refusedBy("cancelled", "The call ended before anyone answered, so it did not run.", q.ID)
	}
	if current.Status == "answered" && current.Answer == toolApprovalAllow &&
		current.ToolCall != nil && current.ToolCall.Digest == callDigest {
		return true, ToolRefusal{}
	}
	if current.Status == "answered" && current.Answer == toolApprovalDeny {
		return false, refusedBy("person", "The person refused this call in Needs you.", q.ID)
	}
	return false, refusedBy("cancelled", "The approval request was cancelled, so the call did not run.", q.ID)
}

// checkToolApprovalReply refuses a reply to a tool_approval request from
// anyone but the local owner: never a worker token, a hosted client or a
// device request made for a relay peer. The route mux already refuses the
// last two on these routes; this check does not rely on it. It also refuses a reply to a request nobody waits on any
// more. The caller holds s.mu.
func (s *service) checkToolApprovalReply(req *http.Request, actor string, q *Question) error {
	if q.Kind != ToolApprovalKind {
		return nil
	}
	_, device := req.Header[deviceHeader]
	if actor != "" || hosted.From(req.Context()) != nil || device {
		return denied()
	}
	if _, waiting := s.needsYouState().toolApprovals[q.ID]; !waiting && q.Status == "pending" {
		return conflict("the tool call is no longer waiting for approval")
	}
	return nil
}

// retireToolApprovals cancels every tool_approval request left pending by a
// service that stopped: no open request can run its tool any more. It
// reports whether it changed the state. Call it after load.
func (s *service) retireToolApprovals() bool {
	changed := false
	for _, run := range s.agentsState().Runs {
		for _, q := range run.Requests {
			if q.Kind == ToolApprovalKind && q.Status == "pending" {
				q.Status, changed = "cancelled", true
			}
		}
	}
	return changed
}
