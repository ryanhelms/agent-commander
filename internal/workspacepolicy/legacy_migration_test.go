package workspacepolicy

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"agentcommander.network/hostkit/privatestore"
	"agentcommander/internal/authorization"
)

func TestLegacyPersonalImportHasNoGrantsAndIsIdempotent(t *testing.T) {
	policy, err := NewPersisted(&memoryPolicyStore{})
	if err != nil {
		t.Fatal(err)
	}
	input := LegacyPersonalProjects{WorkspaceID: "ws-owner", ProjectIDs: []string{"p-two", "p-one"}}
	if err := ImportLegacyPersonalProjects(policy, input); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(input.ProjectIDs, []string{"p-two", "p-one"}) {
		t.Fatal("import mutated caller's IDs")
	}
	first, err := policy.CurrentVersion()
	if err != nil {
		t.Fatal(err)
	}
	stored, err := policy.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Workspaces) != 1 || stored.Workspaces[0].ID != input.WorkspaceID || stored.Workspaces[0].Grants == nil || len(stored.Workspaces[0].Grants) != 0 || len(stored.Principals) != 0 || len(stored.Operations) != 0 || len(stored.Attachments) != 0 || len(stored.Projects) != 2 {
		t.Fatalf("import introduced authority or lost associations: %+v", stored)
	}
	if stored.Projects[0].ID != "p-one" || stored.Projects[1].ID != "p-two" || stored.Projects[0].WorkspaceID != input.WorkspaceID || len(stored.Projects[0].Members) != 0 {
		t.Fatalf("unexpected project associations: %+v", stored.Projects)
	}
	if err := ImportLegacyPersonalProjects(policy, LegacyPersonalProjects{WorkspaceID: "ws-owner", ProjectIDs: []string{"p-one", "p-two"}}); err != nil {
		t.Fatalf("idempotent retry: %v", err)
	}
	second, err := policy.CurrentVersion()
	if err != nil || second != first {
		t.Fatalf("retry rewrote policy: %+v -> %+v: %v", first, second, err)
	}
	evaluator, err := newEvaluator(stored)
	if err != nil {
		t.Fatal(err)
	}
	principal := authorization.Principal{Kind: "user", ID: "another-user"}
	decision, err := evaluator.evaluateRequest(context.Background(), authorization.Request{InstanceID: stored.InstanceID, PolicyEpoch: stored.PolicyEpoch, Principal: principal, Execution: authorization.Execution{Actor: principal}, Target: authorization.Target{WorkspaceID: "ws-owner", ProjectID: "p-one"}, Operation: authorization.Operation{ID: "projects.read", Version: 1, Action: "read"}})
	if err != nil || decision.Outcome != authorization.Deny {
		t.Fatalf("import granted access: %+v %v", decision, err)
	}
}

func TestLegacyPersonalImportRejectsMalformedInputs(t *testing.T) {
	for _, input := range []LegacyPersonalProjects{
		{}, {WorkspaceID: "../workspace"}, {WorkspaceID: "ws", ProjectIDs: []string{"p", "p"}},
		{WorkspaceID: "ws", ProjectIDs: []string{"/checkout"}}, {WorkspaceID: "ws", ProjectIDs: []string{string([]byte{0xff})}},
	} {
		store := &memoryPolicyStore{}
		policy, _ := NewPersisted(store)
		if err := ImportLegacyPersonalProjects(policy, input); !errors.Is(err, ErrLegacyAssociationInvalid) {
			t.Fatalf("accepted %+v: %v", input, err)
		}
		if store.raw != nil {
			t.Fatal("invalid import wrote policy")
		}
	}
}

func TestLegacyPersonalImportNeverOverwritesPolicy(t *testing.T) {
	t.Run("existing grants", func(t *testing.T) {
		policy, _ := NewPersisted(&memoryPolicyStore{})
		original, _, _, _ := fixture()
		if err := policy.Initialize(original); err != nil {
			t.Fatal(err)
		}
		before, _ := policy.Load()
		if err := ImportLegacyPersonalProjects(policy, LegacyPersonalProjects{WorkspaceID: "ws", ProjectIDs: []string{"p1", "p2"}}); !errors.Is(err, ErrLegacyAssociationConflict) {
			t.Fatalf("existing grants: %v", err)
		}
		after, err := policy.Load()
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatalf("existing policy changed: %v", err)
		}
	})
	t.Run("advanced revision", func(t *testing.T) {
		policy, _ := NewPersisted(&memoryPolicyStore{})
		input := LegacyPersonalProjects{WorkspaceID: "ws", ProjectIDs: []string{"p1"}}
		if err := ImportLegacyPersonalProjects(policy, input); err != nil {
			t.Fatal(err)
		}
		version, _ := policy.CurrentVersion()
		updated, _ := policy.Load()
		updated.Revision++
		if err := policy.Replace(version, updated); err != nil {
			t.Fatal(err)
		}
		if err := ImportLegacyPersonalProjects(policy, input); !errors.Is(err, ErrLegacyAssociationConflict) {
			t.Fatalf("advanced policy: %v", err)
		}
	})
}

func TestLegacyPersonalImportDoesNotHideStorageUncertainty(t *testing.T) {
	store := &memoryPolicyStore{err: privatestore.ErrWriteUncertain}
	policy, _ := NewPersisted(store)
	if err := ImportLegacyPersonalProjects(policy, LegacyPersonalProjects{WorkspaceID: "ws"}); !errors.Is(err, privatestore.ErrWriteUncertain) {
		t.Fatalf("uncertain write: %v", err)
	}
}

func TestLegacyPersonalImportConcurrentRetries(t *testing.T) {
	policy, _ := NewPersisted(&memoryPolicyStore{})
	input := LegacyPersonalProjects{WorkspaceID: "ws", ProjectIDs: []string{"p1"}}
	start := make(chan struct{})
	errorsOut := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; errorsOut <- ImportLegacyPersonalProjects(policy, input) }()
	}
	close(start)
	wg.Wait()
	close(errorsOut)
	for err := range errorsOut {
		if err != nil {
			t.Fatalf("concurrent retry: %v", err)
		}
	}
	snapshot, err := policy.Load()
	if err != nil || snapshot.Revision != 1 || len(snapshot.Projects) != 1 {
		t.Fatalf("concurrent import: %+v %v", snapshot, err)
	}
}
