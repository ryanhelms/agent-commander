package service

import (
	"context"
	"log"
	"maps"
	"strings"
	"time"

	"agentcommander/internal/harness"
)

type workerCredentialResolver interface {
	ResolveWorkerCredentialProfile(context.Context, string) (string, error)
}

type credentialWorker struct {
	RunID, Binding string
	Session        NativeSession
	Generation     int
}

func credentialCandidate(w *Worker) (credentialWorker, bool) {
	if w == nil || !strings.EqualFold(strings.TrimSpace(w.Client), "codex") || w.NativeSession == nil || w.ProviderBinding == "" ||
		w.ProviderAvailability == providerChecking || w.ProviderAvailability == providerReattaching || w.ProviderAvailability == providerExited {
		return credentialWorker{}, false
	}
	switch w.State {
	case "working", "waiting", "idle", "completed":
		key := credentialWorker{RunID: w.RunID, Binding: w.ProviderBinding, Session: *w.NativeSession}
		if w.Control != nil {
			key.Generation = w.Control.Generation
		}
		return key, true
	default:
		return credentialWorker{}, false
	}
}

type credentialWarning struct {
	worker credentialWorker
	text   string
}

func (s *service) observeWorkerCredentials(routes *harnessRoutes, launcher Launcher) {
	resolver, ok := launcher.(workerCredentialResolver)
	if !ok {
		return
	}
	wake := make(chan struct{}, 1)
	wake <- struct{}{}
	s.mu.Lock()
	committed := s.stateCommitted
	s.stateCommitted = func() {
		committed()
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	s.mu.Unlock()
	go s.followWorkerCredentials(routes, resolver, wake)
}

func (s *service) followWorkerCredentials(routes *harnessRoutes, resolver workerCredentialResolver, wake <-chan struct{}) {
	var monitor *harness.Monitor
	var changed <-chan struct{}
	var done <-chan struct{}
	var recheckLivePanes <-chan time.Time
	for {
		select {
		case <-done:
			return
		case <-wake:
		case <-changed:
		case <-recheckLivePanes:
		}
		candidates := s.credentialWorkers()
		if monitor == nil && len(candidates) != 0 {
			var err error
			monitor, err = routes.get()
			if err != nil {
				log.Printf("harness credential monitor: %v", err)
				return
			}
			changed, done = monitor.CredentialChanges(), monitor.Done()
			monitor.Start()
		}
		recheckLivePanes = nil
		if monitor != nil && s.refreshCredentialWarnings(monitor.CodexCredential, resolver, candidates) {
			// A runner killed externally might not report its exit. Recheck
			// live panes while a warning is displayed, without probing auth.
			recheckLivePanes = time.After(2 * time.Second)
		}
	}
}

func (s *service) credentialWorkers() map[string]credentialWorker {
	s.mu.Lock()
	defer s.mu.Unlock()
	workers := map[string]credentialWorker{}
	for _, r := range s.agentsState().Runs {
		if r.Status == "stopping" || r.Status == "stopped" {
			continue
		}
		for _, worker := range r.Workers {
			if key, ok := credentialCandidate(worker); ok {
				workers[worker.ID] = key
			}
		}
	}
	return workers
}

func (s *service) refreshCredentialWarnings(observe func() harness.CredentialObservation, resolver workerCredentialResolver, candidates map[string]credentialWorker) bool {
	observation := observe()
	next := map[string]credentialWarning{}
	var text string
	switch observation.State {
	case harness.SignedOut:
		text = "This worker’s Codex profile is signed out. Sign in again from Harnesses."
	case harness.Expired:
		text = "Sign-in for this worker’s Codex profile expired. Sign in again from Harnesses."
	}
	if text != "" && observation.Profile != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for id, worker := range candidates {
			if profile, err := resolver.ResolveWorkerCredentialProfile(ctx, id); err == nil && profile == observation.Profile {
				next[id] = credentialWarning{worker: worker, text: text}
			}
		}
	}
	if observe() != observation {
		return false // The newer observation has its own wake.
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, warning := range next {
		r, w := s.worker(id)
		if current, ok := credentialCandidate(w); !ok || current != warning.worker || r.Status == "stopping" || r.Status == "stopped" {
			delete(next, id)
		}
	}
	agents := s.agentsState()
	if maps.Equal(next, agents.credentialWarnings) {
		return len(next) != 0
	}
	agents.credentialWarnings = next
	if feed := agents.workspace; feed != nil {
		feed.rebuild(agents.Runs)
	}
	s.publish(topicWorkspaceChanged)
	return len(next) != 0
}

// projectCredentialWarning runs under s.mu. It never changes provider state,
// the durable worker, or the real error that a caller already has to handle.
func (s *service) projectCredentialWarning(w *Worker) *Worker {
	if warning, exists := s.agentsState().credentialWarnings[w.ID]; exists && w.Error == "" {
		if current, ok := credentialCandidate(w); ok && current == warning.worker {
			copy := *w
			copy.Error = warning.text
			return &copy
		}
	}
	return w
}

func (s *service) projectRunCredentialWarnings(run *Run) *Run {
	if run.Status == "stopping" || run.Status == "stopped" {
		return run
	}
	var projected *Run
	for i, worker := range run.Workers {
		if copy := s.projectCredentialWarning(worker); copy != worker {
			if projected == nil {
				value := *run
				value.Workers = append([]*Worker(nil), run.Workers...)
				projected = &value
			}
			projected.Workers[i] = copy
		}
	}
	if projected != nil {
		return projected
	}
	return run
}
