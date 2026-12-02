package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Monitor keeps harness status current. It compares fingerprints on change
// notifications and probes only affected harnesses. A timer handles known
// deadlines and provides a fingerprint fallback on platforms without a watcher.
type Monitor struct {
	env               Env
	entries           []Entry // active catalog, guarded by mu
	catalogStateDir   string
	catalogMu         sync.Mutex // serializes reading and applying verified disk snapshots
	catalogFiles      [2]os.FileInfo
	catalogReceipt    SignedCatalogReceipt // guarded by mu
	entryGenerations  map[string]uint64
	probeCancels      map[string]context.CancelFunc
	settingsPath      string
	interval          time.Duration
	newWatcher        func() (statusChangeWatcher, error)
	pathsChanged      chan struct{}
	statusChanged     chan struct{}
	credentialChanged chan struct{}
	settings          atomic.Pointer[map[string]Settings] // immutable, published after saving

	mu sync.Mutex
	// contributed holds the third-party plugins' entries, after the catalog.
	contributed []Entry
	statuses    map[string]Status
	prints      map[string]statusFingerprint
	inFlight    map[string]chan struct{}
	again       map[string]bool
	pending     map[string]bool
	// A fresh Codex probe supersedes any previous optional account lookup.
	cancelCodexAccount context.CancelFunc
	codexObservation   CredentialObservation
	claudeObservation  CredentialObservation
	runCheck           func(id string) error
	keychain           map[string]keychainPrint
	subs               map[chan []Status]struct{}
	sessions           *sessions

	start  sync.Once
	ready  chan struct{}
	stop   context.CancelFunc
	ctx    context.Context
	loaded bool
}

// NewMonitor reads saved settings from stateDir. Nothing runs until Start or the first read.
func NewMonitor(stateDir string, env Env) (*Monitor, error) {
	entries, err := Catalog()
	if err != nil {
		return nil, err
	}
	m, err := newMonitor(stateDir, env, entries)
	if err == nil {
		m.catalogStateDir = stateDir
		m.syncCatalog()
	}
	return m, err
}

func newMonitor(stateDir string, env Env, entries []Entry) (*Monitor, error) {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Monitor{env: env, entries: entries, settingsPath: filepath.Join(stateDir, "harness-settings.json"),
		interval: time.Second, statuses: map[string]Status{}, prints: map[string]statusFingerprint{},
		inFlight: map[string]chan struct{}{}, again: map[string]bool{}, pending: map[string]bool{}, keychain: map[string]keychainPrint{}, subs: map[chan []Status]struct{}{},
		newWatcher: newStatusChangeWatcher, pathsChanged: make(chan struct{}, 1), statusChanged: make(chan struct{}, 1),
		credentialChanged: make(chan struct{}, 1),
		ready:             make(chan struct{}), ctx: ctx, stop: cancel}
	m.entryGenerations = make(map[string]uint64)
	m.probeCancels = make(map[string]context.CancelFunc)
	m.sessions = newSessions(stateDir, env, m.Recheck)
	raw, err := os.ReadFile(m.settingsPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var saved map[string]Settings
	if len(raw) > 0 && json.Unmarshal(raw, &saved) != nil {
		return nil, errors.New("invalid harness settings")
	}
	m.settings.Store(&saved)
	return m, nil
}

// SetRunCheck supplies the launcher's own test for whether a managed harness can
// start a run. Call it before the first read.
func (m *Monitor) SetRunCheck(check func(id string) error) { m.runCheck = check }

// Start runs the first full check and the watch loop. It is safe to call more than once.
func (m *Monitor) Start() {
	m.start.Do(func() { go m.watch() })
}

// Close stops the watch loop.
func (m *Monitor) Close() { m.stop() }

func (m *Monitor) entryLocked(id string) (Entry, bool) {
	for _, e := range m.allLocked() {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// allLocked lists the catalog, then the contributed entries. The caller holds
// m.mu and must not change the result.
func (m *Monitor) allLocked() []Entry {
	if len(m.contributed) == 0 {
		return m.entries
	}
	return append(slices.Clip(m.entries), m.contributed...)
}

// all copies every entry, for a caller that does not hold m.mu.
func (m *Monitor) all() []Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.allLocked())
}

// SetContributed replaces the entries third-party plugins contribute. A
// removed entry leaves the list at once, in a new stream frame; an added or
// changed one is checked again in the background. Contributed IDs are
// dotted, so they never replace a catalog entry.
func (m *Monitor) SetContributed(entries []Entry) {
	next := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if e.Contribution != nil && strings.Contains(e.ID, ".") {
			next = append(next, e)
		}
	}
	m.mu.Lock()
	previous := map[string]Entry{}
	for _, e := range m.contributed {
		previous[e.ID] = e
	}
	m.contributed = next
	var recheck []string
	for _, e := range next {
		if old, had := previous[e.ID]; !had || !reflect.DeepEqual(old, e) {
			recheck = append(recheck, e.ID)
		}
		delete(previous, e.ID)
	}
	for id := range previous {
		delete(m.statuses, id)
		delete(m.prints, id)
		delete(m.pending, id)
	}
	loaded := m.loaded
	if loaded && len(previous) > 0 {
		m.broadcastLocked(m.snapshotLocked())
	}
	m.mu.Unlock()
	if len(recheck) != 0 || len(previous) != 0 {
		wakeMonitor(m.pathsChanged)
	}
	if loaded {
		for _, id := range recheck {
			m.Recheck(id)
		}
	}
}

func (m *Monitor) settingsFor(id string) Settings {
	if s, ok := (*m.settings.Load())[id]; ok {
		return s
	}
	return Settings{Enabled: true}
}

// LaunchSettings returns the saved settings for a resolved harness ID without
// starting the monitor or querying the provider.
func (m *Monitor) LaunchSettings(id string) Settings {
	return m.settingsFor(id)
}

func (m *Monitor) checkAll() {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	initial := make(map[string]Entry)
	for _, e := range m.all() {
		if m.ctx.Err() != nil {
			break
		}
		initial[e.ID] = e
		wg.Add(1)
		go func(e Entry) {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
			case <-m.ctx.Done():
				return
			}
			defer func() { <-slots }()
			m.checkInitial(e)
		}(e)
	}
	wg.Wait()
	m.mu.Lock()
	for _, e := range m.allLocked() {
		if !reflect.DeepEqual(initial[e.ID], e) {
			m.pending[e.ID] = true
		}
	}
	m.loaded = true
	m.mu.Unlock()
}

// checkInitial joins an on-demand probe of the same harness or accepts a
// recently probed status when its inputs still match.
func (m *Monitor) checkInitial(e Entry) {
	print := m.fingerprint(e)
	m.mu.Lock()
	current, ok := m.entryLocked(e.ID)
	if !ok || !reflect.DeepEqual(current, e) || m.ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	done := m.inFlight[e.ID]
	if done != nil {
		// Preserve the active probe's fingerprint. The watcher scans again
		// after startup to catch any difference while that probe was running.
		wakeMonitor(m.pathsChanged)
	} else {
		status := m.statuses[e.ID]
		now := m.env.Now()
		fresh := status.CheckedAt.Add(minSpacing).After(now) &&
			(status.Auth.ExpiresAt == nil || status.Auth.ExpiresAt.After(now))
		if fresh && m.prints[e.ID].equal(print) {
			m.mu.Unlock()
			return
		}
		m.prints[e.ID] = print
		done = m.startProbeLocked(e, false)
	}
	m.mu.Unlock()
	select {
	case <-done:
	case <-m.ctx.Done():
	}
}

type codexProfile struct {
	path string
	info os.FileInfo
}

func observeCodexProfile(env Env, e Entry) codexProfile {
	if e.ID != "codex" || !e.Managed {
		return codexProfile{}
	}
	path, info := env.profileDirectory(e)
	if info == nil {
		return codexProfile{}
	}
	return resolveCodexProfile(path, info)
}

func resolveCodexProfile(path string, info os.FileInfo) codexProfile {
	if !filepath.IsAbs(path) || info == nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return codexProfile{}
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return codexProfile{}
	}
	resolved, err := os.Stat(canonical)
	if err != nil || resolved.Mode().Perm()&0077 != 0 || !os.SameFile(info, resolved) {
		return codexProfile{}
	}
	return codexProfile{path: canonical, info: info}
}

func (p codexProfile) matches(other codexProfile) bool {
	if p.info == nil || other.info == nil {
		return p.info == nil && other.info == nil
	}
	return p.path == other.path && os.SameFile(p.info, other.info)
}

// checkOne publishes a probe together with the identity used for any follow-up.
func (m *Monitor) checkOne(ctx context.Context, e Entry, generation uint64) (Status, codexProfile) {
	if ctx.Err() != nil {
		return Status{}, codexProfile{}
	}
	m.mu.Lock()
	settings := m.settingsFor(e.ID)
	m.mu.Unlock()
	profile := observeCodexProfile(m.env, e)
	claude := claudeCredentialProbe{profile: observeClaudeProfile(m.env, e)}
	var next Status
	if e.Contribution != nil {
		next = checkContributed(m.env, e, settings)
	} else {
		env := m.env
		if m.catalogStateDir != "" {
			env.Run = func(ctx context.Context, dir string, vars []string, argv ...string) ([]byte, int, error) {
				m.syncCatalog()
				if err := ctx.Err(); err != nil {
					return nil, -1, err
				}
				return m.env.Run(ctx, dir, vars, argv...)
			}
		}
		next = check(m.catalogProbeContext(ctx, e, generation), env, e, settings, profile, &claude)
	}
	m.syncCatalog()
	if ctx.Err() != nil {
		return Status{}, codexProfile{}
	}
	if e.Managed && m.runCheck != nil {
		if err := m.runCheck(e.ID); err != nil {
			next.RunBlocker = err.Error()
		}
	}
	if !profile.matches(observeCodexProfile(m.env, e)) || next.Auth == codexProfileChangedAuth() {
		next.Auth = codexProfileChangedAuth()
		profile = codexProfile{}
		m.markCredentialProfileChanged("codex", generation)
	}
	if claude.changed || claude.profile != observeClaudeProfile(m.env, e) {
		next.Auth = claudeProfileChangedAuth()
		claude = claudeCredentialProbe{}
		m.markCredentialProfileChanged("claude", generation)
	}
	observation := CredentialObservation{Profile: profile.identity(), State: next.Auth.State}
	if e.ID == "claude" {
		observation = CredentialObservation{}
		if claude.profile.id != "" && !claude.alternate {
			observation = CredentialObservation{Profile: claude.profile.id, State: claude.state}
		}
	}
	m.syncCatalog()
	m.publishEntry(next, &e, generation, &observation)
	return next, profile
}

// Publish sign-in first. A newer status probe cancels this optional query and
// supersedes its result.
func (m *Monitor) checkCodexAccount(ctx context.Context, e Entry, generation uint64, next Status, profile codexProfile) {
	m.syncCatalog()
	if ctx.Err() != nil {
		return
	}
	if !profile.matches(observeCodexProfile(m.env, e)) {
		m.markCredentialProfileChanged("codex", generation)
		return
	}
	account, plan := queryCodexAccount(m.catalogProbeContext(ctx, e, generation), m.env, next.Executable, profile.path)
	m.syncCatalog()
	if ctx.Err() != nil {
		return
	}
	if !profile.matches(observeCodexProfile(m.env, e)) {
		m.markCredentialProfileChanged("codex", generation)
		return
	}
	if account == "" && plan == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.entryLocked(next.ID)
	if ctx.Err() == nil && ok && m.entryGenerations[e.ID] == generation && reflect.DeepEqual(current, e) {
		next.Auth.Account, next.Auth.Plan = account, plan
		m.publishLocked(next)
	}
}

func (m *Monitor) markCredentialProfileChanged(id string, generation uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.entryLocked(id); exists && m.entryGenerations[id] == generation {
		m.pending[id] = true
		wakeMonitor(m.statusChanged)
	}
}

func (m *Monitor) publishEntry(next Status, expected *Entry, generation uint64, observation *CredentialObservation) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// A probe of an entry withdrawn while it ran publishes nothing.
	entry, current := m.entryLocked(next.ID)
	if !current || expected != nil && (m.entryGenerations[next.ID] != generation || !reflect.DeepEqual(entry, *expected)) || m.ctx.Err() != nil {
		return
	}
	if prev, had := m.statuses[next.ID]; had && next.CheckedAt.Before(prev.CheckedAt) {
		return
	}
	if observation != nil && entry.Managed {
		switch entry.ID {
		case "codex":
			m.recordCredentialObservation(&m.codexObservation, *observation)
		case "claude":
			m.recordCredentialObservation(&m.claudeObservation, *observation)
		}
	}
	m.publishLocked(next)
}

// publishLocked sets the status using the latest durable settings. The caller
// holds m.mu.
func (m *Monitor) publishLocked(next Status) {
	prev, had := m.statuses[next.ID]
	if had && next.CheckedAt.Before(prev.CheckedAt) {
		return
	}
	next.Settings = m.settingsFor(next.ID)
	next.Changed = ""
	m.statuses[next.ID] = next
	wakeMonitor(m.statusChanged)
	if !m.loaded {
		return
	}
	changed := changeKind(prev, next)
	if had && changed == "" {
		return
	}
	frame := m.snapshotLocked()
	for i := range frame {
		if frame[i].ID == next.ID {
			frame[i].Changed = changed
		}
	}
	m.broadcastLocked(frame)
}

func (m *Monitor) publish(next Status) { m.publishEntry(next, nil, 0, nil) }

// broadcastLocked sends a frame to every subscriber. The caller holds m.mu.
func (m *Monitor) broadcastLocked(frame []Status) {
	for ch := range m.subs {
		select {
		case ch <- frame:
		default:
			// A slow reader gets the newest frame; drop the stale one first.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- frame:
			default:
			}
		}
	}
}

func changeKind(prev, next Status) string {
	switch {
	case prev.Installed != next.Installed || prev.Executable != next.Executable:
		return "installed"
	case !reflect.DeepEqual(prev.Auth, next.Auth) || prev.RunBlocker != next.RunBlocker:
		return "auth"
	case prev.Version != next.Version:
		return "version"
	case prev.Settings != next.Settings:
		return "settings"
	case !reflect.DeepEqual(prev.ACP, next.ACP) || prev.Install != next.Install || prev.Login != next.Login:
		return "installed"
	case prev.Name != next.Name || prev.PluginVersion != next.PluginVersion || prev.Accent != next.Accent ||
		!reflect.DeepEqual(prev.Models, next.Models):
		return "plugin"
	}
	return ""
}

func (m *Monitor) snapshotLocked() []Status {
	all := m.allLocked()
	out := make([]Status, 0, len(all))
	for _, e := range all {
		if s, ok := m.statuses[e.ID]; ok {
			s.Changed = ""
			out = append(out, s)
		}
	}
	return out
}

// List waits for the first full check, then returns every harness in catalog order.
func (m *Monitor) List(ctx context.Context) ([]Status, error) {
	m.syncCatalog()
	m.Start()
	select {
	case <-m.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	for {
		m.mu.Lock()
		var done <-chan struct{}
		if m.catalogReceipt.Revision != 0 && m.ctx.Err() == nil {
			// A refresh removes old statuses immediately. Wait for the
			// active snapshot's probes so a list read includes its entries.
			for _, entry := range m.entries {
				if _, known := m.statuses[entry.ID]; !known {
					done = m.inFlight[entry.ID]
					if done == nil {
						done = m.startProbeLocked(entry, true)
					}
					break
				}
			}
		}
		if done == nil {
			list := m.snapshotLocked()
			m.mu.Unlock()
			return list, nil
		}
		m.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-m.ctx.Done():
			return nil, m.ctx.Err()
		}
	}
}

// Subscribe returns the current list and a channel that carries each changed list.
func (m *Monitor) Subscribe(ctx context.Context) ([]Status, <-chan []Status, func(), error) {
	_, err := m.List(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	ch := make(chan []Status, 1)
	m.mu.Lock()
	m.subs[ch] = struct{}{}
	first := m.snapshotLocked()
	m.mu.Unlock()
	return first, ch, func() {
		m.mu.Lock()
		delete(m.subs, ch)
		m.mu.Unlock()
	}, nil
}

// Check starts or joins a fresh probe of one harness and returns its status.
func (m *Monitor) Check(ctx context.Context, id string) (Status, error) {
	m.syncCatalog()
	return m.waitStatus(ctx, id, true, nil)
}

// Recheck schedules a background probe of one harness, coalescing overlapping requests.
func (m *Monitor) Recheck(id string) {
	m.mu.Lock()
	e, ok := m.entryLocked(id)
	if !ok || m.ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	if m.inFlight[id] != nil {
		m.again[id] = true
	} else {
		m.startProbeLocked(e, false)
	}
	m.mu.Unlock()
}

// startProbeLocked registers and starts a probe. The caller holds m.mu and
// has already checked that this entry has no probe in flight.
func (m *Monitor) startProbeLocked(e Entry, recordFingerprint bool) chan struct{} {
	id := e.ID
	if id == "codex" && m.cancelCodexAccount != nil {
		m.cancelCodexAccount()
		m.cancelCodexAccount = nil
	}
	done := make(chan struct{})
	m.inFlight[id] = done
	delete(m.pending, id)
	generation := m.entryGenerations[id]
	ctx, cancelProbe := context.WithCancel(m.ctx)
	m.probeCancels[id] = cancelProbe
	go func() {
		defer close(done)
		m.syncCatalog()
		if recordFingerprint && ctx.Err() == nil {
			print := m.fingerprint(e)
			m.mu.Lock()
			if current, ok := m.entryLocked(id); ok && m.entryGenerations[id] == generation && reflect.DeepEqual(current, e) {
				m.prints[id] = print
			}
			m.mu.Unlock()
		}
		for {
			status, profile := m.checkOne(ctx, e, generation)
			cancelProbe()
			m.mu.Lock()
			current, ok := m.entryLocked(id)
			if ok && m.ctx.Err() == nil && (m.again[id] || m.entryGenerations[id] != generation || !reflect.DeepEqual(current, e)) {
				if generation != m.entryGenerations[id] {
					delete(m.pending, id)
					wakeMonitor(m.pathsChanged)
				}
				e = current
				generation = m.entryGenerations[id]
				ctx, cancelProbe = context.WithCancel(m.ctx)
				m.probeCancels[id] = cancelProbe
				delete(m.again, id)
				m.mu.Unlock()
				continue
			}
			delete(m.inFlight, id)
			delete(m.probeCancels, id)
			delete(m.again, id)
			// Keep account metadata in this result when available, while
			// letting the next request start a fresh version and auth probe.
			var accountCtx context.Context
			var cancel context.CancelFunc
			if ok && profile.info != nil && status.Auth.State == SignedIn && m.ctx.Err() == nil {
				accountCtx, cancel = context.WithCancel(m.ctx)
				m.cancelCodexAccount = cancel
			}
			m.mu.Unlock()
			wakeMonitor(m.statusChanged)
			if cancel != nil {
				m.checkCodexAccount(accountCtx, e, generation, status, profile)
				cancel()
			}
			return
		}
	}()
	return done
}

// ErrUnknown reports a harness ID that is not in the catalog.
var ErrUnknown = errors.New("harness not found")

// UpdateSettings saves one harness's settings and publishes the change.
func (m *Monitor) UpdateSettings(ctx context.Context, id string, next Settings) (Status, error) {
	m.syncCatalog()
	m.mu.Lock()
	e, ok := m.entryLocked(id)
	if !ok {
		m.mu.Unlock()
		return Status{}, ErrUnknown
	}
	if next.DefaultModel != "" && len(e.Models) > 0 && !contains(e.Models, next.DefaultModel) {
		m.mu.Unlock()
		return Status{}, fmt.Errorf("%s does not offer the model %q", e.Name, next.DefaultModel)
	}
	if len(next.DefaultModel) > 100 || strings.ContainsAny(next.DefaultModel, "\r\n\x00") {
		m.mu.Unlock()
		return Status{}, errors.New("invalid model name")
	}
	if err := ctx.Err(); err != nil {
		m.mu.Unlock()
		return Status{}, err
	}
	if err := m.ctx.Err(); err != nil {
		m.mu.Unlock()
		return Status{}, err
	}
	current := *m.settings.Load()
	saved := make(map[string]Settings, len(current)+1)
	maps.Copy(saved, current)
	saved[id] = next
	raw, err := json.MarshalIndent(saved, "", "  ")
	if err == nil {
		err = writeAtomic(ctx, m.settingsPath, raw)
	}
	if err != nil {
		m.mu.Unlock()
		return Status{}, err
	}
	m.settings.Store(&saved)
	status, known := m.statuses[id]
	if known {
		status.Settings = next
		m.publishLocked(status)
		m.mu.Unlock()
		return status, nil
	}
	m.mu.Unlock()

	return m.waitStatus(ctx, id, false, nil)
}

// waitStatus returns a cached status when allowed or starts or joins a probe
// for this entry only. Canceling one caller leaves the shared probe running.
func (m *Monitor) waitStatus(ctx context.Context, id string, refresh bool, generation *uint64) (Status, error) {
	for {
		if err := ctx.Err(); err != nil {
			return Status{}, err
		}
		m.mu.Lock()
		if err := m.ctx.Err(); err != nil {
			m.mu.Unlock()
			return Status{}, err
		}
		e, ok := m.entryLocked(id)
		if !ok {
			m.mu.Unlock()
			return Status{}, ErrUnknown
		}
		if generation != nil && m.entryGenerations[id] != *generation {
			m.mu.Unlock()
			return Status{}, errCatalogEntryChanged
		}
		status, known := m.statuses[id]
		if known && !refresh {
			m.mu.Unlock()
			return status, nil
		}
		done := m.inFlight[id]
		if done == nil {
			done = m.startProbeLocked(e, !m.loaded || !known)
		}
		m.mu.Unlock()
		select {
		case <-done:
			refresh = false
		case <-ctx.Done():
			return Status{}, ctx.Err()
		case <-m.ctx.Done():
			return Status{}, m.ctx.Err()
		}
	}
}

func contains(items []string, item string) bool {
	for _, v := range items {
		if v == item {
			return true
		}
	}
	return false
}

func writeAtomic(ctx context.Context, path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".harness-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := errors.Join(tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (m *Monitor) watch() {
	if m.ctx.Err() != nil {
		close(m.ready)
		return
	}
	m.syncCatalog()
	watcher, err := m.newWatcher()
	var changes <-chan struct{}
	var ticks <-chan time.Time
	var paths []string
	vnodeWatcher, _ := watcher.(vnodeChangeWatcher)
	setPaths := func() {
		if watcher == nil {
			return
		}
		if vnodeWatcher != nil {
			files, directories := m.vnodePaths()
			if err := vnodeWatcher.SetVnodePaths(files, directories); err != nil {
				log.Printf("harness status watcher: cannot set native path watches: %v", err)
			}
		}
		next := m.watchDirectories()
		if slices.Equal(paths, next) {
			return
		}
		if err := watcher.SetPaths(next); err != nil {
			log.Printf("harness status watcher: cannot set paths: %v", err)
			return
		}
		paths = next
	}
	if err != nil {
		log.Printf("harness status watcher: %v", err)
	}
	if watcher != nil {
		defer watcher.Close()
		changes = watcher.Changes()
		setPaths()
	} else if err == nil {
		ticker := time.NewTicker(m.interval)
		defer ticker.Stop()
		ticks = ticker.C
	}
	m.syncCatalog()
	m.checkAll()
	close(m.ready)

	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		var due <-chan time.Time
		if deadline := m.scheduleChanges(); !deadline.IsZero() {
			timer.Reset(deadline.Sub(m.env.Now()))
			due = timer.C
		}
		select {
		case <-m.ctx.Done():
			return
		case _, ok := <-changes:
			if ok {
				m.syncCatalog()
				setPaths()
				m.scan(watcher.TakeKeychainChange())
			} else {
				changes = nil
				log.Printf("harness status watcher: notification stream closed")
			}
		case <-m.pathsChanged:
			m.syncCatalog()
			setPaths()
			m.scan(false)
		case <-m.statusChanged:
		case <-due:
		case <-ticks:
			m.syncCatalog()
			m.scan(false)
		}
		timer.Stop()
	}
}

func wakeMonitor(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// minSpacing bounds how often a busy credential store can re-run one status command.
const minSpacing = 2 * time.Second

// scan marks only dependencies whose fingerprints actually changed. Keychain
// notifications can arrive without a detectable change to the database file.
func (m *Monitor) scan(keychainChanged bool) {
	if keychainChanged {
		m.mu.Lock()
		clear(m.keychain)
		m.mu.Unlock()
	}
	for _, e := range m.all() {
		if m.ctx.Err() != nil {
			return
		}
		print := m.fingerprint(e)
		m.mu.Lock()
		if current, ok := m.entryLocked(e.ID); ok && reflect.DeepEqual(current, e) {
			// Claude keys its custom profile's Keychain item to the config
			// directory. Let the native status command check that item.
			claudeProfileChanged := keychainChanged && e.KeychainService != "" && m.env.claudeConfigDir(e) != ""
			// Codex can store the managed profile's auth in the Keychain
			// without writing auth.json. Let Codex resolve its storage.
			codexProfileChanged := keychainChanged && e.ID == "codex" && e.Managed && m.env.profileHome(e) != ""
			if claudeProfileChanged || codexProfileChanged || !m.prints[e.ID].equal(print) {
				m.pending[e.ID] = true
			}
			m.prints[e.ID] = print
		}
		m.mu.Unlock()
	}
}

// scheduleChanges starts dirty and expired checks that are due and returns the
// earliest remaining deadline. Clean or inactive entries need no timer.
func (m *Monitor) scheduleChanges() time.Time {
	now := m.env.Now()
	var next time.Time
	var due []string
	m.mu.Lock()
	for _, e := range m.allLocked() {
		if m.inFlight[e.ID] != nil {
			continue
		}
		s := m.statuses[e.ID]
		deadline := s.CheckedAt.Add(minSpacing)
		if !m.pending[e.ID] {
			if s.Auth.State != SignedIn || s.Auth.ExpiresAt == nil {
				continue
			}
			if s.Auth.ExpiresAt.After(deadline) {
				deadline = *s.Auth.ExpiresAt
			}
		}
		if !deadline.After(now) {
			delete(m.pending, e.ID)
			due = append(due, e.ID)
		} else if next.IsZero() || deadline.Before(next) {
			next = deadline
		}
	}
	m.mu.Unlock()
	for _, id := range due {
		m.Recheck(id)
	}
	return next
}

// vnodePaths covers known executables and managed credentials directly. The
// wider FSEvents stream still follows paths declared by other catalog entries.
func (m *Monitor) vnodePaths() (files, directories []string) {
	searchDirs := unique(m.env.SearchDirs())
	for _, dir := range searchDirs {
		directories = appendAbsoluteWatchPath(directories, dir)
	}
	if m.catalogStateDir != "" {
		source, proof, _ := signedCatalogPaths(m.catalogStateDir)
		files = append(files, source, proof)
	}
	for _, entry := range m.all() {
		credentials, profiles := m.env.managedCredentialPaths(entry)
		files = append(files, credentials...)
		directories = append(directories, profiles...)
		files = m.env.appendExecutableWatchPaths(files, entry, searchDirs)
	}
	return unique(files), unique(directories)
}

// Watch directories, not the inode of a credential file that a CLI may
// replace. Missing paths are represented by their nearest existing directory
// until a notification allows the watcher to move closer to the target.
func (m *Monitor) watchDirectories() []string {
	var dirs []string
	add := func(path string) {
		if !filepath.IsAbs(path) {
			return
		}
		for {
			if info, err := os.Stat(path); err == nil && info.IsDir() {
				dirs = append(dirs, path)
				return
			}
			parent := filepath.Dir(path)
			if parent == path {
				return
			}
			path = parent
		}
	}
	for _, dir := range m.env.SearchDirs() {
		add(dir)
	}
	if m.catalogStateDir != "" {
		_, proofPath, _ := signedCatalogPaths(m.catalogStateDir)
		add(filepath.Dir(proofPath))
	}
	for _, e := range m.all() {
		for _, path := range m.env.WatchPaths(e) {
			add(path)
		}
		if e.Contribution != nil {
			add(e.Contribution.Adapter)
		}
		if e.KeychainService != "" {
			add(filepath.Join(m.env.Home, "Library", "Keychains"))
		}
	}
	dirs = unique(dirs)
	sort.Strings(dirs)
	return dirs
}

type keychainPrint struct {
	file os.FileInfo
	item string
}

// keychainItem returns the item's own modification date. The keychain file changes
// on any app's write, so the item is read, attributes only, just when the file moved.
func (m *Monitor) keychainItem(entry Entry) string {
	service := entry.KeychainService
	file, _ := os.Stat(filepath.Join(m.env.Home, "Library", "Keychains", "login.keychain-db"))
	m.mu.Lock()
	cached, ok := m.keychain[service]
	current, selected := m.entryLocked(entry.ID)
	generation := m.entryGenerations[entry.ID]
	m.mu.Unlock()
	if !selected || !reflect.DeepEqual(current, entry) {
		return ""
	}
	if ok && (cached.file == nil && file == nil || file != nil && os.SameFile(cached.file, file) && statPrint(cached.file) == statPrint(file)) {
		return cached.item
	}
	ctx, cancel := context.WithTimeout(m.ctx, 3*time.Second)
	defer cancel()
	// Neither -g nor -w: the secret is never requested.
	out, code, err := m.env.Run(m.catalogProbeContext(ctx, entry, generation), m.env.Home, []string{"HOME=" + m.env.Home}, "/usr/bin/security", "find-generic-password", "-s", service)
	item := "absent"
	if err == nil && code == 0 {
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, `"mdat"`) {
				item = strings.TrimSpace(line)
			}
		}
	}
	m.mu.Lock()
	m.keychain[service] = keychainPrint{file, item}
	m.mu.Unlock()
	return item
}

type statusFingerprint struct {
	properties string
	files      map[string]os.FileInfo
}

func (p statusFingerprint) equal(other statusFingerprint) bool {
	if p.properties != other.properties || len(p.files) != len(other.files) {
		return false
	}
	for path, info := range p.files {
		if !os.SameFile(info, other.files[path]) {
			return false
		}
	}
	return true
}

// fingerprint compares dependency metadata and identity without opening a
// credential file. CLI updates can atomically replace a file with the same
// mode, modification time and size.
func (m *Monitor) fingerprint(e Entry) statusFingerprint {
	var b strings.Builder
	files := make(map[string]os.FileInfo)
	stamp := func(path string) os.FileInfo {
		if path == "" {
			return nil
		}
		info, _ := os.Stat(path)
		if info != nil {
			files[path] = info
		}
		b.WriteString(statPrint(info))
		return info
	}
	path := m.env.executable(e)
	b.WriteString("executable=" + path)
	stamp(path)
	b.WriteByte(';')
	if e.ACPAdapter != "" {
		path := m.env.adapterPath(e.ACPAdapter)
		b.WriteString(e.ACPAdapter + "=" + path)
		stamp(path)
		b.WriteByte(';')
	}
	if c := e.Contribution; c != nil {
		b.WriteString("adapter=" + c.Adapter)
		stamp(c.Adapter)
		b.WriteByte(';')
	} else {
		fmt.Fprintf(&b, "install=%t;", installAction(m.env, e).Available)
	}
	if e.Profile != nil {
		b.WriteString("profile=" + m.env.profileHome(e) + ";")
	}
	for _, key := range e.CredentialEnv {
		if m.env.Getenv(key) != "" {
			b.WriteString(key + ";")
		}
	}
	if e.KeychainService != "" {
		if profile := observeClaudeProfile(m.env, e); profile.id != "" {
			// Directory writes such as Claude's logs do not change identity or mode.
			fmt.Fprintf(&b, "claude-profile=%s:%d;", profile.id, profile.mode)
		}
		if config := m.env.claudeConfigDir(e); config != "" {
			b.WriteString("claude-config=" + config + ";")
		} else {
			b.WriteString("keychain=" + m.keychainItem(e) + ";")
		}
	}
	paths, profileFiles, profileRoots := m.env.watchPaths(e)
	for _, path := range paths {
		b.WriteString(path)
		if info := stamp(path); info != nil && info.IsDir() {
			// ReadDir returns entries sorted by name.
			names, _ := os.ReadDir(path)
			b.WriteByte('[')
			for _, n := range names {
				b.WriteString(n.Name())
				stamp(filepath.Join(path, n.Name()))
				b.WriteByte(',')
			}
			b.WriteByte(']')
		}
		b.WriteString(";")
	}
	for _, path := range profileFiles {
		b.WriteString(path)
		stamp(path)
		b.WriteByte(';')
	}
	// App Server can change its databases, log files and temp directories
	// during a status query. Only profile identity and permissions affect auth.
	for _, path := range profileRoots {
		b.WriteString(path)
		if info, err := os.Stat(path); err == nil {
			files[path] = info
			fmt.Fprintf(&b, ":%d", info.Mode())
		}
		b.WriteByte(';')
	}
	return statusFingerprint{properties: b.String(), files: files}
}

func statPrint(info os.FileInfo) string {
	if info == nil {
		return ":absent"
	}
	return fmt.Sprintf(":%d:%d:%d", info.Size(), info.ModTime().UnixNano(), info.Mode())
}
