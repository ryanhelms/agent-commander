package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// The hooks point (item 6.6). A plugin's hooks.operations entry observes or
// vetoes one operation: run start, a scoped tool call, a workspace hand-off
// or a coding worker's commit. Observing is a Decorator: the operation runs
// as before and each observer hears how it ended, off the request path.
// Vetoing is a Chain of Responsibility: each consented veto hook is asked in
// turn, and the first that blocks ends the chain. A hook that times out,
// crashed or answers badly blocks too (fail closed), and the block offers
// the person "Allow once" and "Disable this hook".
//
// Nothing a plugin sends can change a hook's state: the owner routes below
// are the only way to allow once or to disable, and plugin removal, disable
// and hook disable are never hooked.

// The hooked operations.
const (
	hookRunStart = pluginapi.HookOperationRunStart
	hookToolCall = pluginapi.HookOperationToolCall
	hookHandoff  = pluginapi.HookOperationHandoff
	hookCommit   = pluginapi.HookOperationCommit
)

// Outcomes an observer hears.
const (
	hookCompleted = pluginapi.HookObservationOutcomeCompleted
	hookFailed    = pluginapi.HookObservationOutcomeFailed
	hookBlocked   = pluginapi.HookObservationOutcomeBlocked
	hookRefused   = pluginapi.HookObservationOutcomeRefused
)

var (
	// hookDeadline bounds one veto hook's answer, including a process
	// start. Tests shorten it.
	hookDeadline = 5 * time.Second
	// hookPassLifetime is how long an "Allow once" waits to be used.
	hookPassLifetime = 10 * time.Minute
)

const (
	maxHookBlocks   = 64
	hookTextLimit   = 4096
	hookObserveWait = 10 * time.Second
	// hooksProjection is the workspace feed section that carries the
	// blocks, so Needs you sees one without a stream of its own.
	hooksProjection = "commander.hooks"
)

// HookSubject is what a hooked operation acts on, as a hook receives it
// (hook-check.schema.json, $defs/subject). Long text is cut to 4096 bytes.
type HookSubject struct {
	RunID       string         `json:"run_id,omitempty"`
	WorkerID    string         `json:"worker_id,omitempty"`
	ProjectPath string         `json:"project_path,omitempty"`
	Client      string         `json:"client,omitempty"`
	Task        string         `json:"task,omitempty"`
	Tool        string         `json:"tool,omitempty"`
	ToolVersion int            `json:"tool_version,omitempty"`
	ToolAction  string         `json:"tool_action,omitempty"`
	Arguments   map[string]any `json:"arguments,omitempty"`
	HandoffID   string         `json:"handoff_id,omitempty"`
	Workspace   string         `json:"workspace,omitempty"`
	Title       string         `json:"title,omitempty"`
	Text        string         `json:"text,omitempty"`
	Message     string         `json:"message,omitempty"`
	Files       []string       `json:"files,omitempty"`
}

// hookText cuts s to the subject's text limit on a character boundary.
func hookText(s string) string {
	if len(s) <= hookTextLimit {
		return s
	}
	cut := hookTextLimit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// HookBlock is one blocked operation: which plugin's hook blocked what, and
// why. GET /v1/hooks/blocks lists the recent ones, newest first, and the
// workspace feed carries them in its commander.hooks section.
type HookBlock struct {
	ID            string                  `json:"id"`
	At            time.Time               `json:"at"`
	Operation     pluginapi.HookOperation `json:"operation"`
	Plugin        string                  `json:"plugin"`
	PluginVersion string                  `json:"plugin_version"`
	Hook          string                  `json:"hook"`
	Reason        string                  `json:"reason"`
	// Failure is timeout, unavailable or invalid when the hook gave no
	// usable answer, and absent when it answered block.
	Failure  string `json:"failure,omitempty"`
	RunID    string `json:"run_id,omitempty"`
	WorkerID string `json:"worker_id,omitempty"`
	Tool     string `json:"tool,omitempty"`
	// Actions are what the person may do: allow_once and disable_hook for
	// a failure, nothing for a hook's own decision.
	Actions []string `json:"actions"`
	// AllowedOnce is true once the person chose "Allow once"; the next
	// identical operation passes this hook one time.
	AllowedOnce bool `json:"allowed_once,omitempty"`
	digest      string
}

// HookStatus is one installed hook, as GET /v1/hooks lists it.
type HookStatus struct {
	ID            string                  `json:"id"`
	Plugin        string                  `json:"plugin"`
	PluginVersion string                  `json:"plugin_version"`
	Operation     pluginapi.HookOperation `json:"operation"`
	Mode          pluginapi.HookEntryMode `json:"mode"`
	Description   string                  `json:"description,omitempty"`
	Disabled      bool                    `json:"disabled"`
}

type hookPass struct {
	hook, digest string
	expires      time.Time
}

// hookRunner finds the bound generation's hooks and runs them. It holds
// only volatile state: the recent blocks and the unused "Allow once"
// passes. The disabled hooks live in plugins/hooks.json.
type hookRunner struct {
	s        *service
	stateDir string
	binding  *toolBinding
	now      func() time.Time

	mu     sync.Mutex
	blocks []*HookBlock
	passes map[string]hookPass // by block ID
}

func newHookRunner(s *service, stateDir string, binding *toolBinding) *hookRunner {
	return &hookRunner{s: s, stateDir: stateDir, binding: binding, now: time.Now, passes: map[string]hookPass{}}
}

// hooks lists the bound hooks for op in the given mode, in plugin and hook
// order, with the generation they came from. Without a plugin host nothing
// can answer a hook, so there are none.
func (h *hookRunner) hooks(op pluginapi.HookOperation, mode pluginapi.HookEntryMode) ([]plugins.Hook, *toolGeneration) {
	if h == nil || h.binding == nil || h.binding.host == nil {
		return nil, nil
	}
	g, _ := h.binding.state()
	if g == nil || g.plugins == nil {
		return nil, nil
	}
	var out []plugins.Hook
	for _, record := range g.plugins.Records {
		for _, hook := range record.Hooks() {
			if hook.Operation == op && (mode == "" || hook.Mode == mode) {
				out = append(out, hook)
			}
		}
	}
	slices.SortFunc(out, func(a, b plugins.Hook) int {
		if c := strings.Compare(a.Plugin.ID, b.Plugin.ID); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, g
}

func (h *hookRunner) disabled() []string {
	ids, err := plugins.DisabledHooks(h.stateDir)
	if err != nil {
		// An unreadable file disables nothing, so every veto still runs.
		log.Printf("hooks: %v", err)
	}
	return ids
}

// active reports whether any hook observes or vetoes op. With no plugins it
// reads nothing and returns at once.
func (h *hookRunner) active(op pluginapi.HookOperation) bool {
	hooks, _ := h.hooks(op, "")
	return len(hooks) > 0
}

func subjectDigest(op pluginapi.HookOperation, subject HookSubject) string {
	raw, _ := json.Marshal(subject)
	return digest(string(op) + "\x00" + string(raw))
}

// check runs op's veto hooks and returns the block, or nil to let op go
// ahead. The caller must not hold s.mu: each hook may take up to
// hookDeadline.
func (h *hookRunner) check(ctx context.Context, op pluginapi.HookOperation, subject HookSubject) *HookBlock {
	hooks, g := h.hooks(op, pluginapi.HookEntryModeVeto)
	if len(hooks) == 0 {
		return nil
	}
	disabled := h.disabled()
	sum := subjectDigest(op, subject)
	for _, hook := range hooks {
		if slices.Contains(disabled, hook.ID) || h.usePass(hook.ID, sum) {
			continue
		}
		block := &HookBlock{
			Operation: op, Plugin: hook.Plugin.ID, PluginVersion: hook.Plugin.Version, Hook: hook.ID,
			RunID: subject.RunID, WorkerID: subject.WorkerID, Tool: subject.Tool, Actions: []string{}, digest: sum,
		}
		if g.plugins.Refused(hook.Plugin.ID) {
			block.Failure, block.Reason = plugins.HookUnavailable, "the plugin's installed files no longer match the digest pinned at install"
			return h.record(block)
		}
		hookCtx, cancel := context.WithTimeout(ctx, hookDeadline)
		decision, err := h.binding.host.CheckHook(hookCtx, hook, subject)
		cancel()
		if ctx.Err() != nil {
			// The caller left; nobody needs the block, and op does not run.
			block.Failure, block.Reason = plugins.HookTimeout, "the request ended while the hook was asked"
			return block
		}
		var failure plugins.HookFailure
		switch {
		case errors.As(err, &failure):
			block.Failure, block.Reason = failure.Kind, hookFailureReason(failure)
			return h.record(block)
		case err != nil:
			block.Failure, block.Reason = plugins.HookUnavailable, err.Error()
			return h.record(block)
		case decision.Decision == pluginapi.HookDecisionDecisionBlock:
			block.Reason = decision.Reason
			return h.record(block)
		}
	}
	return nil
}

func hookFailureReason(f plugins.HookFailure) string {
	switch f.Kind {
	case plugins.HookTimeout:
		return fmt.Sprintf("the hook did not answer within %s, so Commander blocked the operation", hookDeadline)
	case plugins.HookInvalid:
		return "the hook's answer was not allow or block with a reason, so Commander blocked the operation: " + f.Err.Error()
	default:
		return "the hook's plugin is not running or has crashed, so Commander blocked the operation: " + f.Err.Error()
	}
}

// record keeps a block, newest first, and shows it in the workspace feed.
func (h *hookRunner) record(block *HookBlock) *HookBlock {
	block.ID, block.At = randomID("hb-"), h.now().UTC()
	if block.Failure != "" {
		block.Actions = []string{"allow_once", "disable_hook"}
	}
	h.mu.Lock()
	h.blocks = append([]*HookBlock{block}, h.blocks...)
	if len(h.blocks) > maxHookBlocks {
		for _, dropped := range h.blocks[maxHookBlocks:] {
			delete(h.passes, dropped.ID)
		}
		h.blocks = h.blocks[:maxHookBlocks]
	}
	view := h.listLocked()
	h.mu.Unlock()
	log.Printf("hook %s of plugin %s blocked %s: %s", block.Hook, block.Plugin, block.Operation, block.Reason)
	h.project(view)
	return block
}

func (h *hookRunner) project(blocks []HookBlock) {
	if h.s == nil {
		return
	}
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	if err := h.s.projectPlugin(hooksProjection, map[string]any{"blocks": blocks}); err != nil {
		log.Printf("hooks: %v", err)
	}
}

func (h *hookRunner) listLocked() []HookBlock {
	out := make([]HookBlock, 0, len(h.blocks))
	for _, b := range h.blocks {
		view := *b
		view.Actions = slices.Clone(b.Actions)
		out = append(out, view)
	}
	return out
}

// usePass spends an unused "Allow once" for this hook and subject.
func (h *hookRunner) usePass(hook, sum string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	for id, pass := range h.passes {
		if now.After(pass.expires) {
			delete(h.passes, id)
			continue
		}
		if pass.hook == hook && pass.digest == sum {
			delete(h.passes, id)
			return true
		}
	}
	return false
}

// allowOnce lets the next identical operation pass the failed hook of this
// block once, within hookPassLifetime. Only a failure can be allowed once: a
// hook's own block stands until the plugin changes its mind or the person
// disables the hook.
func (h *hookRunner) allowOnce(id string) (HookBlock, error) {
	h.mu.Lock()
	var block *HookBlock
	for _, b := range h.blocks {
		if b.ID == id {
			block = b
		}
	}
	switch {
	case block == nil:
		h.mu.Unlock()
		return HookBlock{}, missing("hook block")
	case block.Failure == "":
		h.mu.Unlock()
		return HookBlock{}, conflict("the hook answered block; only a hook that failed to answer can be allowed once")
	case block.AllowedOnce:
		h.mu.Unlock()
		return HookBlock{}, conflict("this block was already allowed once")
	}
	block.AllowedOnce = true
	block.Actions = slices.DeleteFunc(block.Actions, func(a string) bool { return a == "allow_once" })
	h.passes[id] = hookPass{hook: block.Hook, digest: block.digest, expires: h.now().Add(hookPassLifetime)}
	view, all := *block, h.listLocked()
	h.mu.Unlock()
	h.project(all)
	return view, nil
}

// observe tells op's observe hooks how it ended. It returns at once; each
// notification has its own deadline and never delays the caller.
func (h *hookRunner) observe(op pluginapi.HookOperation, subject HookSubject, outcome pluginapi.HookObservationOutcome, block *HookBlock) {
	hooks, _ := h.hooks(op, pluginapi.HookEntryModeObserve)
	if len(hooks) == 0 {
		return
	}
	raw, err := json.Marshal(subject)
	if err != nil {
		return
	}
	observation := pluginapi.HookObservation{Outcome: outcome, Subject: raw}
	if block != nil {
		observation.BlockedBy = &pluginapi.HookObservationBlockedBy{Plugin: block.Plugin, Hook: block.Hook, Reason: hookText(block.Reason)}
	}
	go func() {
		disabled := h.disabled()
		for _, hook := range hooks {
			if slices.Contains(disabled, hook.ID) {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), hookObserveWait)
			if err := h.binding.host.ObserveHook(ctx, hook, observation); err != nil {
				log.Printf("hook %s of plugin %s: cannot deliver %s: %v", hook.ID, hook.Plugin.ID, op, err)
			}
			cancel()
		}
	}()
}

// statusRecorder keeps the status a wrapped handler wrote.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// hookedSubject reads what a hooked route's operation acts on from its
// request and bounded body. It returns false to skip the hooks, such as for
// a caller the route will refuse anyway; it must not keep s.mu.
type hookedSubject func(r *http.Request, body []byte) (HookSubject, bool)

// hooked wraps a route whose operation hooks may observe or veto. With no
// hook for op it calls next directly, so a service without plugins sees no
// change. A veto answers 403 with the block, naming the plugin, the hook and
// the reason.
func (s *service) hooked(op pluginapi.HookOperation, limit int64, subject hookedSubject, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.hooks.active(op) {
			next(w, r)
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		if err != nil {
			respondError(w, bad("request exceeds size limit or could not be read"))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		subj, ok := subject(r, raw)
		if !ok {
			next(w, r)
			return
		}
		if block := s.hooks.check(r.Context(), op, subj); block != nil {
			respondBlocked(w, block)
			s.hooks.observe(op, subj, hookBlocked, block)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		recorder := &statusRecorder{ResponseWriter: w}
		next(recorder, r)
		outcome := hookCompleted
		if recorder.status >= 300 {
			outcome = hookFailed
		}
		s.hooks.observe(op, subj, outcome, nil)
	}
}

func respondBlocked(w http.ResponseWriter, block *HookBlock) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(struct {
		Error   string     `json:"error"`
		Blocked *HookBlock `json:"blocked"`
	}{fmt.Sprintf("plugin %s blocked %s with hook %s: %s", block.Plugin, block.Operation, block.Hook, block.Reason), block})
}

// registerHookRoutes adds the owner's hook routes. None is hooked, and no
// plugin method reaches them, so a plugin cannot keep the person from
// disabling its hook.
func (s *service) registerHookRoutes(mux *routeMux) {
	mux.handle("GET /v1/hooks", ownerOnly, s.listHooks)
	mux.handle("GET /v1/hooks/blocks", ownerOnly, s.listHookBlocks)
	mux.handle("POST /v1/hooks/blocks/{block}/allow-once", ownerOnly, s.allowHookOnce)
	mux.handle("POST /v1/hooks/{hook}/disable", ownerOnly, s.setHookDisabled(true))
	mux.handle("POST /v1/hooks/{hook}/enable", ownerOnly, s.setHookDisabled(false))
}

// HookList is the body of GET /v1/hooks.
type HookList struct {
	Hooks []HookStatus `json:"hooks"`
}

func (s *service) hookList() HookList {
	list := HookList{Hooks: []HookStatus{}}
	disabled := s.hooks.disabled()
	for _, op := range []pluginapi.HookOperation{hookRunStart, hookToolCall, hookHandoff, hookCommit} {
		hooks, _ := s.hooks.hooks(op, "")
		for _, hook := range hooks {
			list.Hooks = append(list.Hooks, HookStatus{
				ID: hook.ID, Plugin: hook.Plugin.ID, PluginVersion: hook.Plugin.Version, Operation: hook.Operation,
				Mode: hook.Mode, Description: hook.Description, Disabled: slices.Contains(disabled, hook.ID),
			})
		}
	}
	return list
}

func writeHookJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *service) listHooks(w http.ResponseWriter, _ *http.Request) {
	writeHookJSON(w, s.hookList())
}

// HookBlockList is the body of GET /v1/hooks/blocks.
type HookBlockList struct {
	Blocks []HookBlock `json:"blocks"`
}

func (s *service) listHookBlocks(w http.ResponseWriter, _ *http.Request) {
	s.hooks.mu.Lock()
	list := HookBlockList{Blocks: s.hooks.listLocked()}
	s.hooks.mu.Unlock()
	writeHookJSON(w, list)
}

func (s *service) allowHookOnce(w http.ResponseWriter, r *http.Request) {
	block, err := s.hooks.allowOnce(r.PathValue("block"))
	if err != nil {
		respondError(w, err)
		return
	}
	writeHookJSON(w, block)
}

// setHookDisabled disables or enables a hook by ID, whether or not its
// plugin is installed now, so a hook stays disabled across updates.
func (s *service) setHookDisabled(disabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("hook")
		if !projectionPluginID.MatchString(id) || len(id) > 64 {
			respondError(w, bad("a hook ID is a dotted lowercase name"))
			return
		}
		if _, err := plugins.SetHookDisabled(s.hooks.stateDir, id, disabled); err != nil {
			respondError(w, fmt.Errorf("save the disabled hooks: %w", err))
			return
		}
		writeHookJSON(w, s.hookList())
	}
}
