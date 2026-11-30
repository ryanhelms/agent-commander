package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"sync"
	"time"

	pluginapi "agentcommander/plugin-api"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// The agentcommander/page/* methods. Render, command, open and close go from
// host to plugin; data and changed go from plugin to host.
const (
	MethodPageRender  = "agentcommander/page/render"
	MethodPageCommand = "agentcommander/page/command"
	MethodPageOpen    = "agentcommander/page/open"
	MethodPageClose   = "agentcommander/page/close"
	MethodPageData    = "agentcommander/page/data"
	MethodPageChanged = "agentcommander/page/changed"
)

// CapabilityPage is the capabilities.ui entry a plugin declares to serve
// declarative pages and to call the page methods.
const CapabilityPage = "page"

// codeCapability is the JSON-RPC error a plugin receives for a host call it
// holds no capability for.
const codeCapability = -32003

// Limits is the budget the host applies to declarative pages.
type Limits struct {
	// UpdateBytes caps one agentcommander/page/data notification's params.
	UpdateBytes int
	// Rate and Burst are each data source's token bucket: updates per second
	// sustained, and how many may arrive at once.
	Rate  float64
	Burst int
	// TreeBytes caps a render result or a static tree file; Nodes caps the
	// nodes in a tree, children included.
	TreeBytes int
	Nodes     int
	// MessageBytes caps a command's args and its result.
	MessageBytes int
	// RouteBytes caps a contributed route's request body and its result.
	RouteBytes int
	// Deadline bounds a render, a command or a route request.
	Deadline time.Duration
}

// DefaultLimits is the budget every service uses.
var DefaultLimits = Limits{
	UpdateBytes: 64 << 10, Rate: 10, Burst: 20,
	TreeBytes: 256 << 10, Nodes: 256, MessageBytes: 16 << 10, RouteBytes: 256 << 10, Deadline: 5 * time.Second,
}

// Errors the page methods return, for the service to map to a status.
var (
	ErrNoPage         = errors.New("the plugin contributes no declarative page with this ID")
	ErrPageCapability = errors.New(`the plugin does not declare capabilities.ui "page"`)
	ErrUnknownCommand = errors.New("the rendered page names no such command")
	ErrPageNotBound   = errors.New("the plugin's process is not bound")
	ErrCommandArgs    = errors.New("command args must be a JSON object of at most 16 KiB")
)

// PageError is a failure the plugin caused, such as a render that does not
// match the page vocabulary or a command the plugin refused.
type PageError struct{ Err error }

func (e PageError) Error() string { return e.Err.Error() }
func (e PageError) Unwrap() error { return e.Err }

// Principal is a plugin as the host knows it when the plugin calls the host
// over its MCP pipe. The pipe itself is the identity: a plugin holds no
// credential, and every call it makes acts as this principal, limited to what
// its manifest declared at install.
type Principal struct {
	ID, Version string
	UI          []string
	// Pages are the declarative pages it contributes, by ID; Sources the data
	// sources those pages declare.
	Pages   map[string]pluginapi.Page
	Sources map[string]bool
}

func (r Record) principal() Principal {
	p := Principal{ID: r.ID, Version: r.Version, Pages: map[string]pluginapi.Page{}, Sources: map[string]bool{}}
	if r.Capabilities != nil {
		for _, ui := range r.Capabilities.UI {
			p.UI = append(p.UI, string(ui))
		}
	}
	if r.Contributes != nil {
		for _, page := range r.Contributes.Pages {
			if page.Kind != pluginapi.PageKindDeclarative {
				continue
			}
			p.Pages[page.ID] = page
			for _, source := range page.Sources {
				p.Sources[source] = true
			}
		}
	}
	return p
}

// Holds reports whether the plugin declared this capabilities.ui entry.
func (p Principal) Holds(ui string) bool { return slices.Contains(p.UI, ui) }

// needsProcess reports whether the host keeps a supervisor for the record:
// it contributes tools, renders a page, answers a web panel's commands,
// serves routes, receives events, answers methods, owns extension points or
// calls other plugins.
func (r Record) needsProcess() bool {
	return len(r.Tools) > 0 || r.servesPages() || r.answersPanels() || len(r.Subscriptions()) > 0 || len(r.Hooks()) > 0 ||
		(len(r.Command) > 0 && (len(r.routes()) > 0 || len(r.Methods) > 0 || len(r.ExtensionPoints) > 0 || len(r.requires()) > 0))
}

// servesPages reports whether the plugin's process renders a page.
func (r Record) servesPages() bool {
	if len(r.Command) == 0 || r.Contributes == nil {
		return false
	}
	for _, page := range r.Contributes.Pages {
		if page.Kind == pluginapi.PageKindDeclarative {
			return true
		}
	}
	return false
}

// hostMethod is one call a plugin may make to the host over its pipe.
type hostMethod struct {
	capability   string
	notification bool
	handle       func(*pageHub, json.RawMessage)
}

// hostMethods is every host call a plugin can make. Each names the
// capability the plugin must have declared.
var hostMethods = map[string]hostMethod{
	MethodPageData:    {capability: CapabilityPage, notification: true, handle: (*pageHub).update},
	MethodPageChanged: {capability: CapabilityPage, notification: true, handle: (*pageHub).changed},
}

// sourceState is one data source's current value and budget.
type sourceState struct {
	value             json.RawMessage
	revision, dropped int
	tokens            float64
	filled            time.Time
	// reported and quiet throttle the drop log to a line per second.
	reported time.Time
	quiet    int
}

// pageHub holds one plugin version's pages: the last tree of each, every
// data source's value, and who is watching. It survives process restarts; a
// restart clears the data and asks viewers to read the tree again.
type pageHub struct {
	principal Principal
	limits    Limits
	now       func() time.Time
	logf      func(string, ...any)

	mu       sync.Mutex
	revision int
	trees    map[string]pluginapi.PageTree
	sources  map[string]*sourceState
	viewers  map[string]int
	watchers map[chan struct{}]struct{}
	// refused counts host calls refused before they reached a source.
	refused int
}

func newPageHub(p Principal, limits Limits, now func() time.Time, logf func(string, ...any)) *pageHub {
	return &pageHub{
		principal: p, limits: limits, now: now, logf: logf, revision: 1,
		trees: map[string]pluginapi.PageTree{}, sources: map[string]*sourceState{},
		viewers: map[string]int{}, watchers: map[chan struct{}]struct{}{},
	}
}

// dispatch routes one agentcommander/* message from the plugin: it checks the
// method exists and the principal holds its capability, then handles it.
func (h *pageHub) dispatch(method string, params json.RawMessage, call bool) (any, error) {
	m, ok := hostMethods[method]
	switch {
	case !ok:
		h.refuse("an unknown method %s", method)
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "method not found: " + method}
	case !h.principal.Holds(m.capability):
		h.refuse("%s without declaring capabilities.ui %q", method, m.capability)
		return nil, &jsonrpc.Error{Code: codeCapability, Message: fmt.Sprintf("%s needs capabilities.ui %q", method, m.capability)}
	case call && m.notification:
		h.refuse("%s as a request; it is a notification", method)
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: method + " is a notification"}
	}
	m.handle(h, params)
	return nil, nil
}

func (h *pageHub) refuse(format string, args ...any) {
	h.mu.Lock()
	h.refused++
	h.mu.Unlock()
	h.logf("plugin %s %s: refused %s", h.principal.ID, h.principal.Version, fmt.Sprintf(format, args...))
}

// update applies one agentcommander/page/data notification, or drops it when
// it is over the size budget, names a source no page declares, exceeds the
// source's rate, or is not valid page data. Each drop is counted and logged.
func (h *pageHub) update(params json.RawMessage) {
	if len(params) > h.limits.UpdateBytes {
		var head struct {
			Source string `json:"source"`
		}
		_ = json.Unmarshal(params, &head)
		h.drop(head.Source, fmt.Sprintf("%d bytes exceeds the %d byte limit", len(params), h.limits.UpdateBytes))
		return
	}
	var update struct {
		Source string          `json:"source"`
		Value  json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(params, &update); err != nil {
		h.drop("", "params are not an object: "+err.Error())
		return
	}
	if !h.principal.Sources[update.Source] {
		h.drop("", fmt.Sprintf("source %q is not declared by any of its pages", update.Source))
		return
	}
	if !h.take(update.Source) {
		h.drop(update.Source, fmt.Sprintf("more than %g updates a second", h.limits.Rate))
		return
	}
	if err := validate("page-data-update", params); err != nil {
		h.drop(update.Source, "not valid page data: "+err.Error())
		return
	}
	h.set(update.Source, update.Value)
}

// take spends one token of the source's bucket.
func (h *pageHub) take(source string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.source(source)
	now := h.now()
	if s.filled.IsZero() {
		s.tokens = float64(h.limits.Burst)
	} else {
		s.tokens = min(float64(h.limits.Burst), s.tokens+now.Sub(s.filled).Seconds()*h.limits.Rate)
	}
	s.filled = now
	if s.tokens < 1 {
		return false
	}
	s.tokens--
	return true
}

func (h *pageHub) source(id string) *sourceState {
	s := h.sources[id]
	if s == nil {
		s = &sourceState{}
		h.sources[id] = s
	}
	return s
}

func (h *pageHub) set(source string, value json.RawMessage) {
	var compact bytes.Buffer
	if json.Compact(&compact, value) != nil {
		return
	}
	h.mu.Lock()
	s := h.source(source)
	s.value = compact.Bytes()
	s.revision++
	h.wakeLocked()
	h.mu.Unlock()
}

// drop counts a dropped update against its source, or against the plugin
// when the source is unknown, and logs it at most once a second per source.
func (h *pageHub) drop(source, reason string) {
	h.mu.Lock()
	if source != "" && !h.principal.Sources[source] {
		source = ""
	}
	var s *sourceState
	if source == "" {
		h.refused++
		s = h.source("")
	} else {
		s = h.source(source)
		s.dropped++
		h.wakeLocked()
	}
	now := h.now()
	if !s.reported.IsZero() && now.Sub(s.reported) < time.Second {
		s.quiet++
		h.mu.Unlock()
		return
	}
	quiet := s.quiet
	s.reported, s.quiet = now, 0
	h.mu.Unlock()
	where := "an update"
	if source != "" {
		where = "an update to " + source
	}
	line := fmt.Sprintf("plugin %s %s: dropped %s: %s", h.principal.ID, h.principal.Version, where, reason)
	if quiet > 0 {
		line += fmt.Sprintf(" (and %d more since the last report)", quiet)
	}
	h.logf("%s", line)
}

// changed handles agentcommander/page/changed: the next read renders again.
func (h *pageHub) changed(params json.RawMessage) {
	var request pluginapi.PageRequest
	if json.Unmarshal(params, &request) != nil || h.principal.Pages[request.Page].ID == "" {
		h.refuse("%s for a page it does not contribute", MethodPageChanged)
		return
	}
	h.mu.Lock()
	delete(h.trees, request.Page)
	h.revision++
	h.wakeLocked()
	h.mu.Unlock()
}

// restarted forgets the trees and data of a process that is gone.
func (h *pageHub) restarted() {
	h.mu.Lock()
	clear(h.trees)
	for id, s := range h.sources {
		if id != "" {
			s.value, s.revision = nil, s.revision+1
		}
	}
	h.revision++
	h.wakeLocked()
	h.mu.Unlock()
}

func (h *pageHub) wakeLocked() {
	for wake := range h.watchers {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// snapshot returns the tree revision and each source the page declares.
func (h *pageHub) snapshot(page pluginapi.Page) (int, []pluginapi.PageSource) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]pluginapi.PageSource, 0, len(page.Sources))
	for _, id := range page.Sources {
		view := pluginapi.PageSource{Source: id}
		if s := h.sources[id]; s != nil {
			view.Revision, view.Dropped = s.revision, s.dropped
			if s.value != nil {
				value := pluginapi.PageData{}
				if json.Unmarshal(s.value, &value) == nil {
					view.Value = &value
				}
			}
		}
		out = append(out, view)
	}
	return h.revision, out
}

// Refused counts the plugin's host calls and updates refused before they
// reached a declared source.
func (h *pageHub) refusedCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.refused
}

func validate(schema string, raw json.RawMessage) error {
	resolved, err := pluginapi.Schema(schema)
	if err != nil {
		return err
	}
	var document any
	if err := json.Unmarshal(raw, &document); err != nil {
		return err
	}
	return resolved.Validate(document)
}

// checkTree applies the rules the vocabulary schema can't express: the node
// limit, no aside inside an aside, and sources the page declares.
func checkTree(tree pluginapi.PageTree, page pluginapi.Page, limit int) error {
	count := 0
	var walk func(nodes []pluginapi.PageNode, inAside bool) error
	walk = func(nodes []pluginapi.PageNode, inAside bool) error {
		for _, node := range nodes {
			count++
			if count > limit {
				return fmt.Errorf("the tree has more than %d nodes", limit)
			}
			if node.Kind == pluginapi.PageNodeKindAside && inAside {
				return errors.New("an aside holds another aside")
			}
			if node.Source != "" && !slices.Contains(page.Sources, node.Source) {
				return fmt.Errorf("a %s binds source %q, which page %s does not declare", node.Kind, node.Source, page.ID)
			}
			if err := walk(node.Children, inAside || node.Kind == pluginapi.PageNodeKindAside); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(tree.Nodes, false)
}

// commands lists every command a tree names.
func commands(nodes []pluginapi.PageNode) []string {
	var out []string
	for _, node := range nodes {
		for _, action := range node.Actions {
			out = append(out, action.Command)
		}
		if node.Control != nil {
			out = append(out, node.Control.Command)
		}
		if node.Submit != nil {
			out = append(out, node.Submit.Command)
		}
		if node.Command != "" {
			out = append(out, node.Command)
		}
		out = append(out, commands(node.Children)...)
	}
	return out
}

// decodeTree checks a tree's size, vocabulary and host rules.
func decodeTree(raw []byte, page pluginapi.Page, limits Limits) (pluginapi.PageTree, error) {
	if len(raw) > limits.TreeBytes {
		return pluginapi.PageTree{}, fmt.Errorf("the tree is %d bytes; the limit is %d", len(raw), limits.TreeBytes)
	}
	if err := validate("page-tree", raw); err != nil {
		return pluginapi.PageTree{}, fmt.Errorf("the tree does not match the page vocabulary: %w", err)
	}
	var tree pluginapi.PageTree
	if err := json.Unmarshal(raw, &tree); err != nil {
		return pluginapi.PageTree{}, err
	}
	return tree, checkTree(tree, page, limits.Nodes)
}

// checkStaticPages refuses an install whose static page tree does not match
// the page vocabulary, so a bad file never reaches the app.
func checkStaticPages(m pluginapi.ManifestV2, pkg string) error {
	if m.Contributes == nil {
		return nil
	}
	for _, page := range m.Contributes.Pages {
		if page.Kind != pluginapi.PageKindDeclarative || page.Source == "" {
			continue
		}
		raw, err := readLimited(filepath.Join(pkg, filepath.FromSlash(page.Source)), int64(DefaultLimits.TreeBytes))
		if err == nil {
			_, err = decodeTree(raw, page, DefaultLimits)
		}
		if err != nil {
			return fmt.Errorf("page %q: %s: %w", page.ID, page.Source, err)
		}
	}
	return nil
}

// declaredPage finds a declarative page of the record and checks the
// plugin may serve it.
func declaredPage(record Record, id string) (Principal, pluginapi.Page, error) {
	p := record.principal()
	page, ok := p.Pages[id]
	if !ok {
		return p, page, ErrNoPage
	}
	if !p.Holds(CapabilityPage) {
		return p, page, ErrPageCapability
	}
	return p, page, nil
}

// pages returns the page hub of a bound record, or nil for a record whose
// pages have no process.
func (h *Host) pages(record Record) *supervisor {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.supervisors[record.ID+"\x00"+record.Version+"\x00"+record.Digest]
}

// RenderPage returns a declarative page: the tree, read from the package
// for a static page or asked of the plugin with agentcommander/page/render,
// and the current value of each data source the page declares. The record
// is one the service bound; call it after the record's digest is checked.
func (h *Host) RenderPage(ctx context.Context, record Record, id string) (pluginapi.PageView, error) {
	_, page, err := declaredPage(record, id)
	if err != nil {
		return pluginapi.PageView{}, err
	}
	sup := h.pages(record)
	view := pluginapi.PageView{Plugin: record.ID, Version: record.Version, Page: page.ID, Title: page.Title, Revision: 1, Sources: []pluginapi.PageSource{}}
	if page.Source != "" {
		raw, err := readLimited(filepath.Join(record.Dir(h.stateDir), filepath.FromSlash(page.Source)), int64(h.limits.TreeBytes))
		if err != nil {
			return view, PageError{fmt.Errorf("read %s: %w", page.Source, err)}
		}
		if view.Tree, err = decodeTree(raw, page, h.limits); err != nil {
			return view, PageError{fmt.Errorf("%s: %w", page.Source, err)}
		}
		if sup != nil {
			view.Revision, view.Sources = sup.pages.snapshot(page)
		}
		return view, nil
	}
	if sup == nil {
		return view, ErrPageNotBound
	}
	if tree, ok := sup.pages.tree(page.ID); ok {
		view.Tree = tree
		view.Revision, view.Sources = sup.pages.snapshot(page)
		return view, nil
	}
	ctx, cancel := context.WithTimeout(ctx, h.limits.Deadline)
	defer cancel()
	raw, err := sup.call(ctx, MethodPageRender, pluginapi.PageRequest{Page: page.ID})
	if err != nil {
		return view, err
	}
	tree, data, err := checkRenderResult(raw, page, h.limits)
	if err != nil {
		return view, PageError{err}
	}
	for source, value := range data {
		sup.pages.set(source, value)
	}
	sup.pages.storeTree(page.ID, tree)
	view.Tree = tree
	view.Revision, view.Sources = sup.pages.snapshot(page)
	return view, nil
}

// checkRenderResult applies the host's rules to an agentcommander/page/render
// result: its size, the page vocabulary, the tree rules, and that it sets
// only sources the page declares. The conformance suite applies the same.
func checkRenderResult(raw json.RawMessage, page pluginapi.Page, limits Limits) (pluginapi.PageTree, map[string]json.RawMessage, error) {
	var result struct {
		Tree json.RawMessage            `json:"tree"`
		Data map[string]json.RawMessage `json:"data"`
	}
	if len(raw) > limits.TreeBytes {
		return pluginapi.PageTree{}, nil, fmt.Errorf("the render result is %d bytes; the limit is %d", len(raw), limits.TreeBytes)
	}
	if err := validate("page-render-result", raw); err != nil {
		return pluginapi.PageTree{}, nil, fmt.Errorf("the render result does not match the page vocabulary: %w", err)
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return pluginapi.PageTree{}, nil, err
	}
	tree, err := decodeTree(result.Tree, page, limits)
	if err != nil {
		return pluginapi.PageTree{}, nil, err
	}
	for source := range result.Data {
		if !slices.Contains(page.Sources, source) {
			return pluginapi.PageTree{}, nil, fmt.Errorf("the render result sets source %q, which page %s does not declare", source, page.ID)
		}
	}
	return tree, result.Data, nil
}

func (h *pageHub) tree(page string) (pluginapi.PageTree, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	tree, ok := h.trees[page]
	return tree, ok
}

func (h *pageHub) storeTree(page string, tree pluginapi.PageTree) {
	h.mu.Lock()
	h.trees[page] = tree
	h.mu.Unlock()
}

// PageCommand sends a press on a page to the plugin with
// agentcommander/page/command and returns the plugin's result. The command
// must be one the rendered tree names; args is a JSON object or empty.
func (h *Host) PageCommand(ctx context.Context, record Record, id, command string, args json.RawMessage) (json.RawMessage, error) {
	_, page, err := declaredPage(record, id)
	if err != nil {
		return nil, err
	}
	view, err := h.RenderPage(ctx, record, id)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(commands(view.Tree.Nodes), command) {
		return nil, ErrUnknownCommand
	}
	return h.press(ctx, record, page, command, args)
}

// press sends one checked command for a page or panel to the plugin's
// process and checks the result's size and shape.
func (h *Host) press(ctx context.Context, record Record, page pluginapi.Page, command string, args json.RawMessage) (json.RawMessage, error) {
	sup := h.pages(record)
	if sup == nil || len(record.Command) == 0 {
		return nil, ErrPageNotBound
	}
	if len(args) > h.limits.MessageBytes {
		return nil, ErrCommandArgs
	}
	params := pluginapi.PageCommand{Page: page.ID, Command: command}
	if len(bytes.TrimSpace(args)) != 0 && string(bytes.TrimSpace(args)) != "null" {
		if args = bytes.TrimSpace(args); args[0] != '{' || !json.Valid(args) {
			return nil, ErrCommandArgs
		}
		params.Args = args
	}
	ctx, cancel := context.WithTimeout(ctx, h.limits.Deadline)
	defer cancel()
	raw, err := sup.call(ctx, MethodPageCommand, params)
	if err != nil {
		return nil, err
	}
	if len(raw) > h.limits.MessageBytes {
		return nil, PageError{fmt.Errorf("the command result exceeds %d bytes", h.limits.MessageBytes)}
	}
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, PageError{errors.New("the command result is not a JSON object")}
	}
	return raw, nil
}

// WatchPage follows a page's data. The channel receives a value after each
// change to any of the plugin's sources or trees; read PageState then. While
// a page has a watcher its process stays up, and the plugin receives
// agentcommander/page/open for it, then page/close when the last watcher
// leaves.
func (h *Host) WatchPage(record Record, id string) (<-chan struct{}, func(), error) {
	_, page, err := declaredPage(record, id)
	if err != nil {
		return nil, nil, err
	}
	sup := h.pages(record)
	if sup == nil {
		// A static page with no process never changes.
		return make(chan struct{}), func() {}, nil
	}
	wake := make(chan struct{}, 1)
	first := sup.pages.watch(wake, page.ID)
	sup.hold()
	if first {
		go sup.notify(MethodPageOpen, pluginapi.PageRequest{Page: page.ID})
	}
	var once sync.Once
	return wake, func() {
		once.Do(func() {
			if sup.pages.unwatch(wake, page.ID) {
				go sup.notify(MethodPageClose, pluginapi.PageRequest{Page: page.ID})
			}
			sup.release()
		})
	}, nil
}

// PageState returns a page's tree revision and each source it declares.
func (h *Host) PageState(record Record, id string) (int, []pluginapi.PageSource, error) {
	_, page, err := declaredPage(record, id)
	if err != nil {
		return 0, nil, err
	}
	sup := h.pages(record)
	if sup == nil {
		return 1, []pluginapi.PageSource{}, nil
	}
	revision, sources := sup.pages.snapshot(page)
	return revision, sources, nil
}

func (h *pageHub) watch(wake chan struct{}, page string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.watchers[wake] = struct{}{}
	h.viewers[page]++
	return h.viewers[page] == 1
}

func (h *pageHub) unwatch(wake chan struct{}, page string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.watchers, wake)
	h.viewers[page]--
	if h.viewers[page] > 0 {
		return false
	}
	delete(h.viewers, page)
	return true
}

// viewed lists the pages with a watcher.
func (h *pageHub) viewed() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for page := range h.viewers {
		out = append(out, page)
	}
	slices.Sort(out)
	return out
}

// defaultLogf writes page budget and refusal lines to the service log.
func defaultLogf(format string, args ...any) { log.Printf(format, args...) }
