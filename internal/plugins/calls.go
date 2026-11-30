package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"agentcommander/internal/contributions"
	pluginapi "agentcommander/plugin-api"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// The contract's calls between plugins and to a point's contributions. A
// plugin never connects to another plugin: it asks the host, and the host
// forwards the request to the plugin that declared the method.
const (
	// MethodPluginsCall goes from the calling plugin to the host.
	MethodPluginsCall = "agentcommander/plugins/call"
	// MethodPluginsHandle goes from the host to the plugin that declared
	// the method.
	MethodPluginsHandle = "agentcommander/plugins/handle"
	// MethodExtensionsList goes from a point's owner to the host and returns
	// the published entries of the points it declared.
	MethodExtensionsList = "agentcommander/extensions/list"
	// MethodExtensionsChanged tells a running owner that the registry
	// changed; it reads the list again.
	MethodExtensionsChanged = "agentcommander/extensions/changed"
)

// ConsentRequires is the consent kind of one plugin named in
// requires.plugins: the person agrees that this plugin may call it and
// contribute to its points.
const ConsentRequires = "requires"

// The bounds on calls between plugins. A nested call passes its parent's
// call ID and inherits that call's deadline; MaxCallDepth caps the chain.
// MaxCallsInFlight caps each caller's open calls, which also bounds a chain
// whose plugins leave the parent out.
const (
	MaxCallDepth     = 4
	MaxCallsInFlight = 4
)

// JSON-RPC errors a calling plugin can receive beside the standard codes.
// codeCapability (-32003) is a call its manifest or consent does not cover.
const (
	codeCallLimit  = -32004
	codeCallFailed = -32005
)

// CallRequest is the params of agentcommander/plugins/call.
type CallRequest struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
	// Parent is the call ID of the call the caller is answering, when this
	// call is part of it.
	Parent string `json:"parent,omitempty"`
}

// CallHandle is the params of agentcommander/plugins/handle. The host sets
// Caller from the pipe the call arrived on, so a plugin cannot name another.
type CallHandle struct {
	Call   string          `json:"call"`
	Method string          `json:"method"`
	Caller CallCaller      `json:"caller"`
	Depth  int             `json:"depth"`
	Params json.RawMessage `json:"params,omitempty"`
}

// CallCaller is the calling plugin as the host knows it.
type CallCaller struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// ExtensionsList is the result of agentcommander/extensions/list.
type ExtensionsList struct {
	Revision      int                      `json:"revision"`
	Contributions []pluginapi.Contribution `json:"contributions"`
}

// callFrame is one call the host forwarded and is waiting on.
type callFrame struct {
	caller, callee string
	depth          int
	deadline       time.Time
}

// callee is a plugin the latest read bound, with the supervisor that answers
// its methods.
type callee struct {
	record Record
	sup    *supervisor
}

// requiresItems lists a manifest's requires.plugins as consent items.
func requiresItems(requires *pluginapi.ManifestV2Requires) []ConsentItem {
	if requires == nil {
		return nil
	}
	items := []ConsentItem{}
	for _, id := range slices.Sorted(maps.Keys(requires.Plugins)) {
		items = append(items, ConsentItem{Kind: ConsentRequires, Value: id})
	}
	return items
}

// checkRequires refuses a manifest that requires itself or names a range the
// host cannot read.
func checkRequires(m pluginapi.ManifestV2) error {
	if m.Requires == nil {
		return nil
	}
	for id, want := range m.Requires.Plugins {
		if id == m.ID {
			return fmt.Errorf("requires.plugins names the plugin itself")
		}
		if err := contributions.CheckRange(want); err != nil {
			return fmt.Errorf("requires.plugins %s: %w", id, err)
		}
	}
	return nil
}

// requires returns the record's requires.plugins, or nil.
func (r Record) requires() map[string]string {
	if r.Requires == nil {
		return nil
	}
	return r.Requires.Plugins
}

// RequiredPlugins is the record's requires.plugins: plugin ID to version range.
func (r Record) RequiredPlugins() map[string]string { return maps.Clone(r.requires()) }

// SetExtensions gives the host the registry snapshot that
// agentcommander/extensions/list reads. Until it is set, the list is empty.
func (h *Host) SetExtensions(read func() pluginapi.ContributionSnapshot) {
	h.mu.Lock()
	h.extensions = read
	h.mu.Unlock()
}

// NotifyExtensions sends agentcommander/extensions/changed to every running
// plugin that declares an extension point. It starts no process.
func (h *Host) NotifyExtensions(revision int) {
	h.mu.Lock()
	var owners []*supervisor
	for _, c := range h.callees {
		if len(c.record.ExtensionPoints) > 0 {
			owners = append(owners, c.sup)
		}
	}
	h.mu.Unlock()
	for _, sup := range owners {
		go sup.notify(MethodExtensionsChanged, map[string]int{"revision": revision})
	}
}

// hostCall handles the calls a plugin makes to the host that are not page
// methods. It reports false for any other method.
func (h *Host) hostCall(from Record, method string, params json.RawMessage, call bool) (any, error, bool) {
	switch method {
	case MethodPluginsCall, MethodExtensionsList:
	default:
		return nil, nil, false
	}
	if !call {
		h.logf("plugin %s %s: refused %s as a notification; it is a request", from.ID, from.Version, method)
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: method + " is a request"}, true
	}
	if method == MethodExtensionsList {
		out, err := h.listExtensions(from)
		return out, err, true
	}
	out, err := h.routeCall(context.Background(), from, params)
	return out, err, true
}

// listExtensions returns the published entries of the points from declares.
func (h *Host) listExtensions(from Record) (ExtensionsList, error) {
	h.mu.Lock()
	read := h.extensions
	h.mu.Unlock()
	out := ExtensionsList{Contributions: []pluginapi.Contribution{}}
	if read == nil {
		return out, nil
	}
	owned := map[string]bool{}
	for _, p := range from.ExtensionPoints {
		owned[p.ID] = true
	}
	snapshot := read()
	out.Revision = snapshot.Revision
	for _, c := range snapshot.Contributions {
		if owned[c.Point] {
			out.Contributions = append(out.Contributions, c)
		}
	}
	return out, nil
}

// routeCall is the Mediator between two plugins. It checks the call against
// the caller's manifest and consent and the host's bounds, then forwards it
// as a Request-Reply to the plugin that declared the method, with a host
// call ID as Correlation Identifier for nested calls.
func (h *Host) routeCall(ctx context.Context, from Record, raw json.RawMessage) (json.RawMessage, error) {
	refuse := func(code int64, format string, args ...any) (json.RawMessage, error) {
		message := fmt.Sprintf(format, args...)
		h.logf("plugin %s %s: refused a call: %s", from.ID, from.Version, message)
		return nil, &jsonrpc.Error{Code: code, Message: message}
	}
	if len(raw) > h.limits.MessageBytes {
		return refuse(codeCallLimit, "the call is %d bytes; the limit is %d", len(raw), h.limits.MessageBytes)
	}
	var request CallRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || request.Method == "" {
		return refuse(jsonrpc.CodeInvalidParams, `a call is {"method": string, "params"?: any, "parent"?: string}`)
	}
	h.mu.Lock()
	var target *callee
	for _, c := range h.callees {
		if slices.ContainsFunc(c.record.Methods, func(m pluginapi.ManifestV2Methods) bool { return m.Name == request.Method }) {
			target = &c
			break
		}
	}
	h.mu.Unlock()
	switch {
	case target == nil:
		return refuse(jsonrpc.CodeMethodNotFound, "no enabled plugin declares the method %s", request.Method)
	case target.record.ID == from.ID:
		return refuse(jsonrpc.CodeInvalidRequest, "a plugin does not call its own method through the host")
	}
	want, named := from.requires()[target.record.ID]
	switch {
	case !named:
		return refuse(codeCapability, "%s belongs to plugin %s, which requires.plugins does not name", request.Method, target.record.ID)
	case !contributions.Satisfies(target.record.Version, want):
		return refuse(codeCapability, "needs plugin %s %s; version %s is enabled", target.record.ID, want, target.record.Version)
	case !slices.Contains(from.Consented(), ConsentItem{Kind: ConsentRequires, Value: target.record.ID}):
		return refuse(codeCapability, "the person has not consented to calls to plugin %s", target.record.ID)
	}
	id, frame, err := h.openCall(from.ID, target.record.ID, request.Parent)
	if err != nil {
		return refuse(codeCallLimit, "%s", err.Error())
	}
	defer h.closeCall(id, from.ID)
	ctx, cancel := context.WithDeadline(ctx, frame.deadline)
	defer cancel()
	params := CallHandle{Call: id, Method: request.Method, Caller: CallCaller{ID: from.ID, Version: from.Version}, Depth: frame.depth}
	if trimmed := bytes.TrimSpace(request.Params); len(trimmed) != 0 {
		params.Params = trimmed
	}
	result, err := target.sup.call(ctx, MethodPluginsHandle, params)
	var plugin PageError
	switch {
	case errors.As(err, &plugin):
		return nil, &jsonrpc.Error{Code: codeCallFailed, Message: fmt.Sprintf("plugin %s refused the call: %s", target.record.ID, plugin.Error())}
	case ctx.Err() != nil:
		return nil, &jsonrpc.Error{Code: codeCallFailed, Message: fmt.Sprintf("plugin %s did not answer in time", target.record.ID)}
	case err != nil:
		return nil, &jsonrpc.Error{Code: codeCallFailed, Message: fmt.Sprintf("plugin %s is unavailable", target.record.ID)}
	case len(result) > h.limits.MessageBytes:
		return nil, &jsonrpc.Error{Code: codeCallLimit, Message: fmt.Sprintf("plugin %s answered with more than %d bytes", target.record.ID, h.limits.MessageBytes)}
	}
	return result, nil
}

// openCall records a call from caller to callee. A parent must be a call
// the caller is answering now.
func (h *Host) openCall(caller, callee, parent string) (string, callFrame, error) {
	h.callMu.Lock()
	defer h.callMu.Unlock()
	frame := callFrame{caller: caller, callee: callee, depth: 1, deadline: time.Now().Add(h.limits.Deadline)}
	if parent != "" {
		up, open := h.calls[parent]
		if !open || up.callee != caller {
			return "", frame, errors.New("the parent is not a call this plugin is answering")
		}
		frame.depth, frame.deadline = up.depth+1, up.deadline
	}
	if frame.depth > MaxCallDepth {
		return "", frame, fmt.Errorf("the call would be %d calls deep; the limit is %d", frame.depth, MaxCallDepth)
	}
	if h.outbound[caller] >= MaxCallsInFlight {
		return "", frame, fmt.Errorf("the plugin already has %d calls in flight", MaxCallsInFlight)
	}
	if h.calls == nil {
		h.calls, h.outbound = map[string]callFrame{}, map[string]int{}
	}
	h.nextCall++
	id := "call-" + strconv.Itoa(h.nextCall)
	h.calls[id] = frame
	h.outbound[caller]++
	return id, frame, nil
}

func (h *Host) closeCall(id, caller string) {
	h.callMu.Lock()
	defer h.callMu.Unlock()
	delete(h.calls, id)
	if h.outbound[caller]--; h.outbound[caller] <= 0 {
		delete(h.outbound, caller)
	}
}
