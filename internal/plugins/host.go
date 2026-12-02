package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"agentcommander/internal/toolregistry"
	pluginapi "agentcommander/plugin-api"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Meta keys Commander attaches to every tools/call it sends a plugin.
const (
	MetaScope    = "agentcommander/scope"
	MetaSettings = "agentcommander/settings"
)

const maxResultBytes = 1 << 20

// Host owns the supervised processes of installed plugins for one service.
// It reads installed.json as often as the service asks, and each read shares
// the process of every plugin version an earlier read already started.
type Host struct {
	stateDir string
	// limits, now and logf govern declarative pages; tests replace them.
	limits Limits
	now    func() time.Time
	logf   func(string, ...any)

	mu          sync.Mutex
	supervisors map[string]*supervisor // by plugin ID, version and digest
	closed      bool
	done        chan struct{}
	// callees are the plugins the latest read bound with a process, by ID:
	// the plugins a call can reach. extensions reads the registry snapshot.
	callees    map[string]callee
	extensions func() pluginapi.ContributionSnapshot

	// callMu guards the calls between plugins the host is forwarding.
	callMu   sync.Mutex
	calls    map[string]callFrame
	outbound map[string]int
	nextCall int

	first *Set
	// Problems lists the plugins the first read refused, such as one whose
	// files changed since install. Their tools stay registered so existing
	// grants still load, and every call reports them unavailable.
	Problems []error
	// retiring counts the processes Retain is still stopping.
	retiring  sync.WaitGroup
	closeOnce sync.Once
}

// Set is the installed plugins as one read of installed.json found them, with
// a registry tool for every contributed tool.
type Set struct {
	Records []Record
	// Disabled lists the installed plugins this read left out.
	Disabled []Record
	Tools    []toolregistry.Tool
	// Problems lists the plugins this read refused.
	Problems   []error
	refused    map[string]error
	uses       map[string]bool // supervisor keys the tools call
	writeTools map[string]boundWriteTool
}

type boundWriteTool struct {
	version int
	owner   *Record
}

// WriteToolEntries returns the named point's entries from the plugin that
// supplied the set's available write tool at that exact version.
func (s *Set) WriteToolEntries(id string, version int, point string) []json.RawMessage {
	if s == nil {
		return nil
	}
	tool, ok := s.writeTools[id]
	if !ok || tool.version != version || tool.owner.Contributes == nil {
		return nil
	}
	return tool.owner.Contributes.Extensions[point]
}

// Refused reports whether this read refused the plugin with this ID.
func (s *Set) Refused(id string) bool { return s != nil && s.refused[id] != nil }

// NewHost returns a host that has read nothing yet.
func NewHost(stateDir string) *Host {
	return &Host{
		stateDir: stateDir, supervisors: map[string]*supervisor{}, done: make(chan struct{}),
		limits: DefaultLimits, now: time.Now, logf: defaultLogf,
	}
}

// Load reads installed.json once and prepares a registry tool for every
// contributed tool. Processes start only when a granted tool is bound.
func Load(stateDir string) (*Host, error) {
	host := NewHost(stateDir)
	set, err := host.Read()
	if err != nil {
		return nil, err
	}
	host.first, host.Problems = set, set.Problems
	return host, nil
}

// Inspect reads installed.json and checks each enabled plugin's files without
// preparing any tools. A disabled plugin is left out of the set, so nothing
// built from it binds its tools, publishes its contributions or keeps its
// process.
func Inspect(stateDir string) (*Set, error) {
	installed, err := List(stateDir)
	if err != nil {
		return nil, err
	}
	set := &Set{refused: map[string]error{}, uses: map[string]bool{}}
	for _, record := range installed {
		if record.Disabled {
			set.Disabled = append(set.Disabled, record)
		} else {
			set.Records = append(set.Records, record)
		}
	}
	installed = set.Records
	for _, record := range installed {
		if err := record.check(stateDir); err != nil {
			refused := fmt.Errorf("plugin %s %s refused: %w", record.ID, record.Version, err)
			set.Problems = append(set.Problems, refused)
			set.refused[record.ID] = refused
		}
	}
	return set, nil
}

// Read reads installed.json as it is now. A plugin version that an earlier
// read prepared keeps its supervisor, so its process is not restarted.
func (h *Host) Read() (*Set, error) {
	set, err := Inspect(h.stateDir)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	callees := map[string]callee{}
	set.writeTools = make(map[string]boundWriteTool)
	defer func() { h.callees = callees }()
	for _, record := range set.Records {
		if !record.needsProcess() {
			continue
		}
		refused := set.refused[record.ID]
		key := record.ID + "\x00" + record.Version + "\x00" + record.Digest
		sup := h.supervisors[key]
		if sup == nil && refused != nil && len(record.Tools) == 0 {
			// A refused plugin with only pages has nothing to keep registered.
			continue
		}
		if sup == nil {
			sup = newSupervisor(record.launch(h.stateDir), func() error { return record.check(h.stateDir) })
			sup.host, sup.record = h, record
			if record.servesPages() {
				sup.pages = newPageHub(record.principal(), h.limits, h.now, h.logf)
			}
			if h.closed {
				sup.close()
			} else {
				h.supervisors[key] = sup
			}
		}
		set.uses[key] = true
		if refused == nil && len(record.Command) > 0 {
			callees[record.ID] = callee{record: record, sup: sup}
		}
		for _, tool := range record.Tools {
			set.Tools = append(set.Tools, h.registryTool(record, tool, sup, refused))
			if refused == nil && tool.toolAction() == toolregistry.Write && record.writeConsented(tool.ID) {
				set.writeTools[tool.ID] = boundWriteTool{version: tool.Version, owner: &record}
			}
		}
	}
	return set, nil
}

// Retain stops the process of every plugin version that none of sets uses,
// such as a version that was replaced or removed after its last worker ended.
func (h *Host) Retain(sets ...*Set) {
	keep := map[string]bool{}
	for _, set := range sets {
		if set != nil {
			maps.Copy(keep, set.uses)
		}
	}
	h.mu.Lock()
	var stop []*supervisor
	for key, sup := range h.supervisors {
		if !keep[key] {
			stop = append(stop, sup)
			delete(h.supervisors, key)
		}
	}
	h.retiring.Add(len(stop))
	h.mu.Unlock()
	// Stopping waits for each process to exit; callers do not, Close does.
	for _, sup := range stop {
		go func() {
			defer h.retiring.Done()
			sup.close()
		}()
	}
}

// Running counts the plugin versions whose supervisors the host keeps.
func (h *Host) Running() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.supervisors)
}

// Live reports whether the process of this plugin version is running.
func (h *Host) Live(record Record) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	sup := h.supervisors[record.ID+"\x00"+record.Version+"\x00"+record.Digest]
	h.mu.Unlock()
	if sup == nil {
		return false
	}
	sup.mu.Lock()
	defer sup.mu.Unlock()
	return sup.session != nil
}

// Done is closed when the host closes.
func (h *Host) Done() <-chan struct{} { return h.done }

// Tools returns the registry tools of the first read, to pass to
// toolregistry.Load.
func (h *Host) Tools() []toolregistry.Tool {
	if h == nil || h.first == nil {
		return nil
	}
	return h.first.Tools
}

// Close stops every plugin process.
func (h *Host) Close() {
	if h == nil {
		return
	}
	h.closeOnce.Do(func() {
		h.mu.Lock()
		h.closed = true
		stop := slices.Collect(maps.Values(h.supervisors))
		clear(h.supervisors)
		h.mu.Unlock()
		close(h.done)
		for _, s := range stop {
			s.close()
		}
		h.retiring.Wait()
	})
}

// check verifies that the installed files still match the pinned digest.
func (r Record) check(stateDir string) error {
	digest, err := Digest(r.Dir(stateDir))
	if err != nil {
		return fmt.Errorf("read installed files: %w", err)
	}
	if digest != r.Digest {
		return errors.New("installed files no longer match the digest pinned at install; reinstall the plugin")
	}
	return nil
}

func (h *Host) registryTool(record Record, tool ToolRecord, sup *supervisor, refused error) toolregistry.Tool {
	return toolregistry.Tool{
		Descriptor: toolregistry.Descriptor{
			ID: tool.ID, Version: tool.Version, Action: tool.toolAction(),
			Description: tool.Description, InputSchema: tool.InputSchema,
		},
		Bind: func(raw json.RawMessage) (toolregistry.Handler, error) {
			// A write tool the person did not consent to stays unavailable.
			if refused != nil || (tool.toolAction() == toolregistry.Write && !record.writeConsented(tool.ID)) {
				return func(context.Context, toolregistry.Scope, map[string]any) (json.RawMessage, error) {
					return nil, toolregistry.ErrUnavailable
				}, nil
			}
			if err := validateSettings(record, raw); err != nil {
				return nil, err
			}
			var settings any
			if len(raw) != 0 {
				if err := json.Unmarshal(raw, &settings); err != nil {
					return nil, err
				}
			}
			sup.warm()
			return func(ctx context.Context, scope toolregistry.Scope, args map[string]any) (json.RawMessage, error) {
				return call(ctx, sup, tool.MCPTool, args, scope, settings)
			}, nil
		},
	}
}

// call is the Adapter from a registry handler to an MCP tools/call.
func call(ctx context.Context, sup *supervisor, name string, args map[string]any, scope toolregistry.Scope, settings any) (json.RawMessage, error) {
	session, generation, err := sup.get(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, toolregistry.ErrUnavailable
	}
	meta := mcp.Meta{MetaScope: map[string]string{
		"run_id": scope.RunID, "worker_id": scope.WorkerID, "project_path": scope.ProjectPath,
	}}
	if settings != nil {
		meta[MetaSettings] = settings
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Meta: meta, Name: name, Arguments: args})
	if err != nil {
		// A missed deadline or broken pipe leaves the process in an unknown
		// state. Stop it; the next call starts a fresh one.
		sup.discard(generation)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, toolregistry.ErrUnavailable
	}
	return encodeResult(result)
}

// encodeResult turns an MCP result into the JSON a scoped tool returns.
// Structured content wins; otherwise a single JSON text block passes through
// and any other text is wrapped. A tool error becomes {"error": text} so the
// agent can see why the plugin refused.
func encodeResult(result *mcp.CallToolResult) (json.RawMessage, error) {
	var texts []string
	omitted := 0
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			texts = append(texts, text.Text)
		} else {
			omitted++
		}
	}
	joined := strings.Join(texts, "\n")
	var out []byte
	var err error
	switch {
	case result.IsError:
		out, err = json.Marshal(map[string]string{"error": joined})
	case result.StructuredContent != nil:
		out, err = json.Marshal(result.StructuredContent)
	case len(texts) == 1 && omitted == 0 && json.Valid([]byte(joined)):
		out = []byte(joined)
	default:
		body := map[string]any{"text": joined}
		if omitted > 0 {
			body["omitted_content"] = omitted
		}
		out, err = json.Marshal(body)
	}
	if err != nil {
		return nil, err
	}
	if len(out) > maxResultBytes {
		return nil, errors.New("plugin result exceeds 1 MiB")
	}
	return out, nil
}

// Verify reports whether the installed files still match the digest pinned at
// install. The service refuses a plugin that fails it.
func (r Record) Verify(stateDir string) error { return r.check(stateDir) }
