package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"agentcommander/internal/toolregistry"
)

const (
	scopedToolTimeout = 5 * time.Second
	scopedToolInput   = 16 << 10
	scopedToolOutput  = 64 << 10
)

func (s *service) scopedToolScope(r *http.Request) (toolregistry.Scope, error) {
	headers := r.Header.Values("Authorization")
	if len(headers) != 1 {
		return toolregistry.Scope{}, &apiError{http.StatusUnauthorized, "scoped tools require a worker credential"}
	}
	bearer, ok := strings.CutPrefix(headers[0], "Bearer ")
	if !ok || bearer == "" {
		return toolregistry.Scope{}, &apiError{http.StatusUnauthorized, "invalid worker credential"}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	actor := s.credentials.Tokens[digest(bearer)]
	if actor == "" {
		return toolregistry.Scope{}, &apiError{http.StatusUnauthorized, "invalid worker credential"}
	}
	return s.scopedToolAccess(r, actor)
}

func (s *service) listScopedTools(w http.ResponseWriter, r *http.Request) {
	scope, err := s.scopedToolScope(r)
	if err != nil {
		respondError(w, err)
		return
	}
	generation := s.tools.generationForWorker(scope.WorkerID)
	if generation == nil || generation.registry == nil {
		respondError(w, denied())
		return
	}
	project := generation.registry.Project(scope.ProjectPath)
	descriptors := []toolregistry.Descriptor{}
	for _, descriptor := range project.Descriptors() {
		if s.tools.permitsPinned(scope.WorkerID, scope.ProjectPath, descriptor.ID, descriptor.Version) {
			descriptors = append(descriptors, descriptor)
		}
	}
	if current, err := s.scopedToolScope(r); err != nil || current != scope {
		respondError(w, denied())
		return
	}
	for _, descriptor := range descriptors {
		if !s.tools.permitsPinned(scope.WorkerID, scope.ProjectPath, descriptor.ID, descriptor.Version) {
			descriptors = []toolregistry.Descriptor{}
			break
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Tools []toolregistry.Descriptor `json:"tools"`
	}{Tools: descriptors})
}

func (s *service) callScopedTool(w http.ResponseWriter, r *http.Request) {
	body := http.MaxBytesReader(w, r.Body, scopedToolInput)
	raw, err := io.ReadAll(body)
	if err != nil || !uniqueInvocationFields(raw) {
		respondError(w, bad("expected a tool ID, version and arguments within the request size limit"))
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var invocation toolregistry.Invocation
	if err := decoder.Decode(&invocation); err != nil || invocation.ID == "" || invocation.Version < 1 {
		respondError(w, bad("expected a tool ID, version and arguments within the request size limit"))
		return
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		respondError(w, bad("unexpected data after the tool invocation"))
		return
	}
	scope, err := s.scopedToolScope(r)
	if err != nil {
		respondError(w, err)
		return
	}
	// The implementation remains pinned; current grants and settings must
	// still authorize it at each sensitive boundary.
	generation := s.tools.generationForWorker(scope.WorkerID)
	if generation == nil || generation.registry == nil {
		respondError(w, denied())
		return
	}
	project := generation.registry.Project(scope.ProjectPath)
	tool, ok := project.Lookup(invocation.ID, invocation.Version)
	if !ok {
		respondError(w, denied())
		return
	}
	if !s.tools.permitsPinned(scope.WorkerID, scope.ProjectPath, invocation.ID, invocation.Version) {
		respondError(w, staleToolGrant())
		return
	}
	args, err := tool.Arguments(invocation.Arguments)
	if err != nil {
		respondError(w, bad(err.Error()))
		return
	}
	if current, err := s.scopedToolScope(r); err != nil || current != scope {
		respondError(w, denied())
		return
	}
	descriptor := tool.Descriptor()
	bound := scope
	bound.ProjectPath = project.Path
	// Veto hooks first, then the person's approval for a write tool: a
	// policy plugin can refuse before anyone is asked. Neither holds s.mu.
	subject := HookSubject{RunID: scope.RunID, WorkerID: scope.WorkerID, ProjectPath: project.Path,
		Tool: descriptor.ID, ToolVersion: descriptor.Version, ToolAction: string(descriptor.Action), Arguments: args}
	if block := s.hooks.check(r.Context(), hookToolCall, subject); block != nil {
		var refusal ToolRefusal
		refusal.Refused.By, refusal.Refused.Reason = "hook", block.Reason
		refusal.Refused.Plugin, refusal.Refused.Hook, refusal.Refused.Block, refusal.Refused.Failure = block.Plugin, block.Hook, block.ID, block.Failure
		writeToolRefusal(w, refusal)
		s.hooks.observe(hookToolCall, subject, hookBlocked, block)
		return
	}
	if current, err := s.scopedToolScope(r); err != nil || current != scope {
		respondError(w, denied())
		return
	}
	if !s.tools.permitsPinned(scope.WorkerID, scope.ProjectPath, invocation.ID, invocation.Version) {
		respondError(w, staleToolGrant())
		return
	}
	if descriptor.Action == toolregistry.Write {
		approve := s.approveWrite
		if approve == nil {
			writeToolRefusal(w, refusedBy("commander", "Nothing here can approve a write tool, so the call did not run.", ""))
			return
		}
		approved, refusal := approve(r.Context(), bound, generation, descriptor, args)
		if !approved {
			if r.Context().Err() == nil {
				writeToolRefusal(w, refusal)
			}
			s.hooks.observe(hookToolCall, subject, hookRefused, nil)
			return
		}
		if current, err := s.scopedToolScope(r); err != nil || current != scope {
			respondError(w, denied())
			return
		}
	}
	if !s.tools.permitsPinned(scope.WorkerID, scope.ProjectPath, invocation.ID, invocation.Version) {
		respondError(w, staleToolGrant())
		return
	}
	// Connector I/O runs outside the service mutex. Recheck the same scope after
	// it returns so a run that stopped while waiting cannot receive the result.
	ctx, cancel := context.WithTimeout(r.Context(), scopedToolTimeout)
	defer cancel()
	result, runErr := tool.Run(ctx, bound, args)
	outcome := hookFailed
	defer func() { s.hooks.observe(hookToolCall, subject, outcome, nil) }()
	current, err := s.scopedToolScope(r)
	if err != nil || current != scope || generation.registry.Project(scope.ProjectPath).Path != project.Path {
		if descriptor.Action == toolregistry.Write {
			respondError(w, &apiError{http.StatusForbidden, "tool result withheld because authorization changed; the external write may already have occurred"})
		} else {
			respondError(w, denied())
		}
		return
	}
	if !s.tools.permitsPinned(scope.WorkerID, scope.ProjectPath, invocation.ID, invocation.Version) {
		message := "tool result withheld because its grant changed or is unavailable"
		if descriptor.Action == toolregistry.Write {
			message += "; the external write may already have occurred"
		}
		respondError(w, &apiError{http.StatusForbidden, message})
		return
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		respondError(w, &apiError{http.StatusGatewayTimeout, "scoped tool timed out"})
	case ctx.Err() != nil:
		return
	case errors.Is(runErr, toolregistry.ErrNotFound):
		respondError(w, missing("scoped tool resource"))
	case errors.Is(runErr, toolregistry.ErrUnavailable):
		respondError(w, &apiError{http.StatusServiceUnavailable, toolregistry.ErrUnavailable.Error()})
	case errors.Is(runErr, toolregistry.ErrRateLimited):
		respondError(w, &apiError{http.StatusTooManyRequests, toolregistry.ErrRateLimited.Error()})
	case runErr != nil || len(result) > scopedToolOutput || !json.Valid(result):
		respondError(w, &apiError{http.StatusBadGateway, "scoped tool failed or returned an invalid result"})
	default:
		outcome = hookCompleted
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(result)
	}
}

func staleToolGrant() error {
	return &apiError{http.StatusForbidden, "tool grant changed or is unavailable; check grants and start a new coordinator"}
}

// Go's JSON decoder accepts case-insensitive field names and duplicate keys.
// Reject ambiguous invocation envelopes before using the ordinary typed decode.
// The future argument adapter is responsible for canonical nested arguments.
func uniqueInvocationFields(raw []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return false
	}
	fields := []string{}
	for decoder.More() {
		token, err := decoder.Token()
		field, ok := token.(string)
		if err != nil || !ok || len(fields) >= 3 {
			return false
		}
		for _, existing := range fields {
			if strings.EqualFold(existing, field) {
				return false
			}
		}
		fields = append(fields, field)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return false
		}
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') {
		return false
	}
	_, err = decoder.Token()
	return errors.Is(err, io.EOF)
}

// writeApprover asks the local owner to approve one write tool call and
// reports whether they allowed exactly this call. The Needs you plugin
// supplies it (service.approveWrite).
type writeApprover func(ctx context.Context, scope toolregistry.Scope, generation *toolGeneration, d toolregistry.Descriptor, args map[string]any) (bool, ToolRefusal)

// ToolRefusal is the body of a scoped tool call that did not run, sent with
// 200 so the agent reads it as the call's result, not as a transport error.
// By is person when the owner refused, expired when nobody answered in time,
// cancelled when the request ended another way, hook when a veto hook
// blocked the call, and commander when the service could not ask.
type ToolRefusal struct {
	Refused struct {
		By      string `json:"by"`
		Reason  string `json:"reason"`
		Request string `json:"request,omitempty"`
		Plugin  string `json:"plugin,omitempty"`
		Hook    string `json:"hook,omitempty"`
		Block   string `json:"block,omitempty"`
		Failure string `json:"failure,omitempty"`
	} `json:"refused"`
}

func writeToolRefusal(w http.ResponseWriter, refusal ToolRefusal) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(refusal)
}

func refusedBy(by, reason, request string) ToolRefusal {
	var r ToolRefusal
	r.Refused.By, r.Refused.Reason, r.Refused.Request = by, reason, request
	return r
}
