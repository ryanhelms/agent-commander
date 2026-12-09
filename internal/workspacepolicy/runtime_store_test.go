//go:build darwin || linux

package workspacepolicy

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"agentcommander.network/hostkit/privatestore"
	"agentcommander/internal/authorization"
)

func TestRuntimeWithRealInstanceStoreFencesPolicyUpdateDuringDecision(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	for _, path := range []string{home, state} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	roots := func() ([]string, error) { return nil, nil }
	registry, err := privatestore.OpenInstanceRegistry(roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := privatestore.InitializeInstanceStore(state, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	originalPolicy, source, request := runtimeFixture(t)
	snapshot, err := originalPolicy.Load()
	if err != nil {
		t.Fatal(err)
	}
	policy, err := NewPersisted(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Initialize(snapshot); err != nil {
		t.Fatal(err)
	}
	version, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	request.InstanceID, request.PolicyEpoch = version.InstanceID, version.Epoch
	source.current.InstanceID, source.current.PolicyEpoch = version.InstanceID, version.Epoch
	updated, err := policy.Load()
	if err != nil {
		t.Fatal(err)
	}
	updated.Revision++
	updated.Workspaces[0].Grants = nil
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	source.beforeCallback = func() { close(entered); <-release }
	runtime, err := NewRuntime(policy, source)
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		decision authorization.Decision
		err      error
	}
	decisionDone := make(chan result, 1)
	go func() {
		decision, err := runtime.Evaluate(context.Background(), request)
		decisionDone <- result{decision, err}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("evaluation did not enter evidence gate")
	}
	attempted, writeDone := make(chan struct{}), make(chan error, 1)
	go func() { close(attempted); writeDone <- policy.Replace(version, updated) }()
	<-attempted
	select {
	case err := <-writeDone:
		t.Fatalf("policy update passed active decision: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	first := <-decisionDone
	if first.err != nil || first.decision.Outcome != authorization.Allow {
		t.Fatalf("before revocation: %+v %v", first.decision, first.err)
	}
	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("policy update remained blocked")
	}
	source.mu.Lock()
	source.current.PolicyRevision = updated.Revision
	source.current.Generation++
	source.beforeCallback = nil
	source.mu.Unlock()
	decision, err := runtime.Evaluate(context.Background(), request)
	if err != nil || decision.Outcome != authorization.Deny {
		t.Fatalf("after revocation: %+v %v", decision, err)
	}
}
