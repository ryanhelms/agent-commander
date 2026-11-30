package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agentcommander/internal/toolregistry"
	pluginapi "agentcommander/plugin-api"
)

// HookPoint is the kernel's hooks point (item 6.6). An observe entry hears
// about an operation after it ends; a veto entry is asked before it and may
// block it. Both need a consented capability for the operation.
const HookPoint = "hooks.operations"

// Contract methods for hooks, host to plugin.
const (
	// MethodHookCheck asks a veto hook whether an operation may go ahead,
	// with a pluginapi.HookCheck. The answer is a pluginapi.HookDecision.
	MethodHookCheck = "agentcommander/hook/check"
	// MethodHookObserved tells an observe hook that an operation ended, as
	// a notification with a pluginapi.HookObservation.
	MethodHookObserved = "agentcommander/hook/observed"
)

// Consent kinds for write tools and hooks. Each widens what a plugin can do
// to the person's work, so an update that adds one asks again.
const (
	// ConsentWrite is one write tool, by ID: each call still waits for the
	// person's approval, but the plugin may ask.
	ConsentWrite = "write"
	// ConsentObserve is one operation an observe hook hears about.
	ConsentObserve = "observe"
	// ConsentVeto is one operation a veto hook may block.
	ConsentVeto = "veto"
)

const maxHooks = 16

// writeItems lists one consent item per contributed write tool.
func writeItems(c *pluginapi.ManifestV2Contributes) []ConsentItem {
	var items []ConsentItem
	if c != nil {
		for _, t := range c.Tools {
			if t.Action == pluginapi.ToolActionWrite {
				items = append(items, ConsentItem{Kind: ConsentWrite, Value: t.ID})
			}
		}
	}
	return items
}

// hookItems lists the capability items for observe and veto operations.
func hookItems(caps *pluginapi.ManifestV2Capabilities) []ConsentItem {
	var items []ConsentItem
	if caps != nil {
		for _, op := range caps.Observe {
			items = append(items, ConsentItem{Kind: ConsentObserve, Value: string(op)})
		}
		for _, op := range caps.Veto {
			items = append(items, ConsentItem{Kind: ConsentVeto, Value: string(op)})
		}
	}
	return items
}

// checkHookEntries applies the hooks point's rules a schema cannot: each ID
// starts with the plugin's ID, each entry has a runtime to answer it, and a
// capability declares its operation in its mode.
func checkHookEntries(m pluginapi.ManifestV2) error {
	if m.Contributes == nil || len(m.Contributes.HooksOperations) == 0 {
		return nil
	}
	if m.Runtime == nil {
		return fmt.Errorf("%s needs a runtime to answer its hooks", HookPoint)
	}
	if len(m.Contributes.HooksOperations) > maxHooks {
		return fmt.Errorf("%s holds at most %d hooks", HookPoint, maxHooks)
	}
	seen := map[string]bool{}
	for _, hook := range m.Contributes.HooksOperations {
		if !strings.HasPrefix(hook.ID, m.ID+".") || seen[hook.ID] {
			return fmt.Errorf("hook id %q must be unique and start with the plugin id %q", hook.ID, m.ID+".")
		}
		seen[hook.ID] = true
		var declared []pluginapi.HookOperation
		capability := "observe"
		if m.Capabilities != nil {
			declared = m.Capabilities.Observe
		}
		if hook.Mode == pluginapi.HookEntryModeVeto {
			capability, declared = "veto", nil
			if m.Capabilities != nil {
				declared = m.Capabilities.Veto
			}
		}
		if !slices.Contains(declared, hook.Operation) {
			return fmt.Errorf("hook %q: declare capabilities.%s %q", hook.ID, capability, hook.Operation)
		}
	}
	return nil
}

// Hook is one hooks.operations entry of a bound plugin version.
type Hook struct {
	pluginapi.HookEntry
	Plugin Record
}

// Hooks lists the record's hooks the person consented to, in manifest order.
// A record without a process has none. An entry whose capability is not
// consented is left out: without consent the plugin has no say.
func (r Record) Hooks() []Hook {
	if r.Contributes == nil || len(r.Contributes.HooksOperations) == 0 || len(r.Command) == 0 {
		return nil
	}
	consented := r.Consented()
	var out []Hook
	for _, entry := range r.Contributes.HooksOperations {
		kind := ConsentObserve
		if entry.Mode == pluginapi.HookEntryModeVeto {
			kind = ConsentVeto
		}
		if !strings.HasPrefix(entry.ID, r.ID+".") ||
			!slices.Contains(consented, ConsentItem{Kind: kind, Value: string(entry.Operation)}) {
			continue
		}
		out = append(out, Hook{HookEntry: entry, Plugin: r})
	}
	return out
}

// writeConsented reports whether the person consented to this write tool.
func (r Record) writeConsented(id string) bool {
	return slices.Contains(r.Consented(), ConsentItem{Kind: ConsentWrite, Value: id})
}

// toolAction is the action a contributed tool registers with. A record
// written before write tools existed holds read tools only.
func (t ToolRecord) toolAction() toolregistry.Action {
	if t.Action == toolregistry.Write {
		return toolregistry.Write
	}
	return toolregistry.Read
}

// HookFailure is a veto hook that gave no usable answer. The service blocks
// the operation: a hook that timed out, crashed or answered badly fails
// closed.
type HookFailure struct {
	// Kind is timeout, unavailable (no process, or it crashed or could not
	// start) or invalid (an error reply, or an answer outside the contract).
	Kind string
	Err  error
}

func (e HookFailure) Error() string { return e.Kind + ": " + e.Err.Error() }
func (e HookFailure) Unwrap() error { return e.Err }

// Hook failure kinds.
const (
	HookTimeout     = "timeout"
	HookUnavailable = "unavailable"
	HookInvalid     = "invalid"
)

// CheckHook asks one veto hook about an operation, starting the plugin's
// process if it is not running. ctx carries the caller's deadline. Every
// error is a HookFailure. A missed deadline stops the plugin's process, as
// for any contract call, so its pages and routes start again next time.
func (h *Host) CheckHook(ctx context.Context, hook Hook, subject any) (pluginapi.HookDecision, error) {
	sup := h.pages(hook.Plugin)
	if sup == nil {
		return pluginapi.HookDecision{}, HookFailure{HookUnavailable, ErrPageNotBound}
	}
	raw, err := json.Marshal(subject)
	if err != nil {
		return pluginapi.HookDecision{}, HookFailure{HookInvalid, err}
	}
	result, err := sup.call(ctx, MethodHookCheck, pluginapi.HookCheck{Hook: hook.ID, Operation: hook.Operation, Subject: raw})
	if err != nil {
		var answered PageError
		switch {
		case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
			return pluginapi.HookDecision{}, HookFailure{HookTimeout, errors.New("the hook did not answer before its deadline")}
		case errors.As(err, &answered):
			return pluginapi.HookDecision{}, HookFailure{HookInvalid, err}
		default:
			return pluginapi.HookDecision{}, HookFailure{HookUnavailable, err}
		}
	}
	schema, err := pluginapi.Schema("hook-decision")
	if err != nil {
		return pluginapi.HookDecision{}, HookFailure{HookInvalid, err}
	}
	var document any
	var decision pluginapi.HookDecision
	if json.Unmarshal(result, &document) != nil || schema.Validate(document) != nil || json.Unmarshal(result, &decision) != nil {
		return pluginapi.HookDecision{}, HookFailure{HookInvalid, errors.New("the hook's answer does not match hook-decision.schema.json")}
	}
	return decision, nil
}

// ObserveHook tells one observe hook that an operation ended, starting the
// plugin's process if it is not running.
func (h *Host) ObserveHook(ctx context.Context, hook Hook, observation pluginapi.HookObservation) error {
	sup := h.pages(hook.Plugin)
	if sup == nil {
		return ErrPageNotBound
	}
	if _, _, err := sup.get(ctx); err != nil {
		return err
	}
	observation.Hook, observation.Operation = hook.ID, hook.Operation
	sup.notify(MethodHookObserved, observation)
	return nil
}

// hooksName is the file that lists the hooks the person disabled, beside
// installed.json. An older build ignores it.
const hooksName = "hooks.json"

type hooksFile struct {
	Schema   int      `json:"schema"`
	Disabled []string `json:"disabled"`
}

// DisabledHooks lists the hook IDs the person disabled. A missing file
// disables none.
func DisabledHooks(stateDir string) ([]string, error) {
	raw, err := readLimited(filepath.Join(Root(stateDir), hooksName), 64<<10)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file hooksFile
	if err := json.Unmarshal(raw, &file); err != nil || file.Schema != 1 {
		return nil, fmt.Errorf("invalid %s", hooksName)
	}
	return file.Disabled, nil
}

// SetHookDisabled disables or enables one hook by ID. Only the local owner's
// route calls it; no plugin method reaches it.
func SetHookDisabled(stateDir, id string, disabled bool) ([]string, error) {
	if !pluginID.MatchString(id) || len(id) > 64 {
		return nil, fmt.Errorf("hook id %q is not a dotted lowercase name", id)
	}
	current, err := DisabledHooks(stateDir)
	if err != nil {
		return nil, err
	}
	next := slices.DeleteFunc(slices.Clone(current), func(h string) bool { return h == id })
	if disabled {
		next = append(next, id)
	}
	slices.Sort(next)
	if slices.Equal(next, current) {
		return current, nil
	}
	raw, err := json.Marshal(hooksFile{Schema: 1, Disabled: append([]string{}, next...)})
	if err != nil {
		return nil, err
	}
	return next, writePrivate(filepath.Join(Root(stateDir), hooksName), raw)
}
