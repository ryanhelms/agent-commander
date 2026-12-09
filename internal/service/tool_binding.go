package service

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"agentcommander/internal/plugins"
	"agentcommander/internal/toolregistry"
)

// toolPollInterval is how often the service checks installed.json and
// tool-grants.json for changes another process made.
var toolPollInterval = time.Second

// Retry a failed unchanged load at a bounded rate, including when calls
// arrive more frequently than the background poll.
const toolLoadRetryInterval = time.Second

// ToolSource says which scoped tools the service binds. Compiled tools are
// fixed for the life of the process. Grants bind live. With Plugins set, the
// installed plugins bind live too, and the host owns their processes.
type ToolSource struct {
	Compiled []toolregistry.Tool
	Plugins  *plugins.Host
}

// ToolGrantError reports grants the service could not bind at startup.
type ToolGrantError struct{ Err error }

func (e ToolGrantError) Error() string { return e.Err.Error() }
func (e ToolGrantError) Unwrap() error { return e.Err }

// toolGeneration is one immutable binding of tools and grants, built from the
// files as one load found them.
type toolGeneration struct {
	registry *toolregistry.Registry
	// plugins is the installed plugins this generation bound. Without a
	// plugin host it is the startup read, and never changes.
	plugins *plugins.Set
}

// toolBinding rebuilds the scoped tool registry when installed.json or
// tool-grants.json changes, and gives each coordinator the generation that
// was current when it was created. Building a generation never touches one a
// worker already holds. Scoped calls retire a pinned binding when they
// observe a different generation or a failed load.
type toolBinding struct {
	stateDir string
	compiled []toolregistry.Tool
	host     *plugins.Host
	static   *plugins.Set
	onLoad   func(*toolGeneration)
	poll     time.Duration
	now      func() time.Time

	// reload serializes loads and the process cleanup that depends on them.
	reload sync.Mutex
	// nextRetry is protected by reload, as are loads and onLoad callbacks.
	nextRetry time.Time
	// mu guards the fields below. Take the service mutex first when both are needed.
	mu        sync.Mutex
	signature string
	current   *toolGeneration
	pins      map[string]*toolGeneration
	loadErr   error
}

func newToolBinding(stateDir string, source ToolSource) (*toolBinding, error) {
	b := &toolBinding{
		stateDir: stateDir, compiled: source.Compiled, host: source.Plugins,
		pins: map[string]*toolGeneration{}, poll: toolPollInterval, now: time.Now,
	}
	if b.host == nil {
		// Plugin tools passed as compiled tools stay as loaded; record what
		// installed.json held at startup so the Plugins page can compare.
		b.static, _ = plugins.Inspect(stateDir)
	}
	b.signature = b.fileSignature()
	generation, err := b.build()
	if err != nil {
		return nil, err
	}
	b.current = generation
	b.report(generation)
	return b, nil
}

func (b *toolBinding) build() (*toolGeneration, error) {
	set, tools := b.static, slices.Clone(b.compiled)
	if b.host != nil {
		var err error
		if set, err = b.host.Read(); err != nil {
			return nil, fmt.Errorf("read installed plugins: %w", err)
		}
		tools = append(tools, set.Tools...)
	}
	registry, err := toolregistry.Load(b.stateDir, tools...)
	if err != nil {
		return nil, ToolGrantError{err}
	}
	return &toolGeneration{registry: registry, plugins: set}, nil
}

func (b *toolBinding) report(g *toolGeneration) {
	if b.host != nil {
		for _, problem := range g.plugins.Problems {
			log.Print(problem)
		}
	}
	// A disabled plugin's grants are kept on purpose; they are not a problem.
	withdrawn := map[string]bool{}
	if g.plugins != nil {
		for _, record := range g.plugins.Disabled {
			for _, tool := range record.Tools {
				withdrawn[tool.ID] = true
			}
		}
	}
	for _, id := range g.registry.UnavailableGrants() {
		if withdrawn[id] {
			continue
		}
		log.Printf("warning: scoped tool %q is unavailable in this build for one or more projects; its grants are preserved but inactive", id)
	}
}

// fileSignature identifies the files a load reads. Commander replaces them by
// rename, so every write changes the inode as well as the time and size.
func (b *toolBinding) fileSignature() string {
	files := []string{filepath.Join(b.stateDir, "tool-grants.json")}
	if b.host != nil {
		files = append(files, filepath.Join(plugins.Root(b.stateDir), "installed.json"))
	}
	var out strings.Builder
	for _, path := range files {
		info, err := os.Lstat(path)
		if err != nil {
			out.WriteString("-;")
			continue
		}
		var dev, ino uint64
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			dev, ino = uint64(st.Dev), st.Ino
		}
		fmt.Fprintf(&out, "%d:%d:%d:%d:%o;", dev, ino, info.Size(), info.ModTime().UnixNano(), info.Mode())
	}
	return out.String()
}

// refresh builds a new generation when the files change. A failed load keeps
// the old generation but denies scoped calls, and retries at a bounded rate
// even if the signature is unchanged. A new signature is tried immediately.
func (b *toolBinding) refresh() {
	if b == nil {
		return
	}
	b.reload.Lock()
	defer b.reload.Unlock()
	signature := b.fileSignature()
	b.mu.Lock()
	same, failed := signature == b.signature, b.loadErr != nil
	b.mu.Unlock()
	if same && (!failed || b.now().Before(b.nextRetry)) {
		return
	}
	generation, err := b.build()
	b.mu.Lock()
	b.signature = signature
	if err != nil {
		b.loadErr = err
		b.mu.Unlock()
		b.nextRetry = b.now().Add(toolLoadRetryInterval)
		log.Printf("scoped tools keep their current binding: %v", err)
		return
	}
	b.current, b.loadErr = generation, nil
	b.mu.Unlock()
	b.nextRetry = time.Time{}
	b.report(generation)
	if b.onLoad != nil {
		b.onLoad(generation)
	}
}

// pin gives a new coordinator the current generation.
func (b *toolBinding) pin(worker string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.pins[worker] = b.current
	b.mu.Unlock()
}

// forWorker returns the registry the worker was pinned to.
func (b *toolBinding) forWorker(worker string) *toolregistry.Registry {
	if generation := b.generationForWorker(worker); generation != nil {
		return generation.registry
	}
	return nil
}

// generationForWorker pins the current generation for workers that have none.
func (b *toolBinding) generationForWorker(worker string) *toolGeneration {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	generation := b.pins[worker]
	if generation == nil {
		generation = b.current
		b.pins[worker] = generation
	}
	return generation
}

// permitsPinned requires the worker's frozen implementation and grant to
// match the latest successfully loaded generation. An observed generation
// change retires the old binding, including a detected revoke and regrant.
func (b *toolBinding) permitsPinned(worker, path, id string, version int) bool {
	if b == nil {
		return false
	}
	b.refresh()
	b.mu.Lock()
	pinned, current, loadErr := b.pins[worker], b.current, b.loadErr
	b.mu.Unlock()
	if pinned == nil || current == nil || loadErr != nil || pinned != current {
		return false
	}
	project := pinned.registry.Project(path)
	if project.Path == "" {
		return false
	}
	_, ok := project.Lookup(id, version)
	return ok
}

// state returns the current generation and the error of the last load, if
// it failed.
func (b *toolBinding) state() (*toolGeneration, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.current, b.loadErr
}

// dropPins forgets the generations of workers that are no longer active.
// The caller holds s.mu, so no coordinator is created between the caller's
// list of active workers and this call.
func (b *toolBinding) dropPins(active map[string]bool) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for worker := range b.pins {
		if !active[worker] {
			delete(b.pins, worker)
		}
	}
}

// sweep stops the process of every plugin version that no generation still
// held uses. A pin added while it runs points at the current generation,
// which it always keeps.
func (b *toolBinding) sweep() {
	if b == nil || b.host == nil {
		return
	}
	b.reload.Lock()
	defer b.reload.Unlock()
	b.mu.Lock()
	sets := []*plugins.Set{b.current.plugins}
	for _, generation := range b.pins {
		sets = append(sets, generation.plugins)
	}
	b.mu.Unlock()
	b.host.Retain(sets...)
}

// syncTools binds any change to installed plugins or grants, then releases
// what only ended coordinators used.
func (s *service) syncTools() {
	if s.tools == nil {
		return
	}
	s.tools.refresh()
	s.mu.Lock()
	s.tools.dropPins(s.activeToolUsers())
	s.mu.Unlock()
	s.tools.sweep()
}

// watchTools checks for changes until the plugin host closes, so the
// contribution stream and plugin processes follow the CLI without a request.
func (s *service) watchTools(done <-chan struct{}) {
	ticker := time.NewTicker(s.tools.poll)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			s.syncTools()
		}
	}
}

// bindingTools binds any pending change before a request that creates a
// coordinator, so the new coordinator starts with it.
func (s *service) bindingTools(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.syncTools()
		next(w, r)
	}
}
