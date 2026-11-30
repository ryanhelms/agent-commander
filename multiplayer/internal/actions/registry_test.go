package actions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	points "agentcommander.network/pilot/internal/registry"
)

func TestBuiltinActionsRegister(t *testing.T) {
	if err := CheckRegistry(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"git.head", "agent.handoff", "host.run", "app.build"} {
		if _, ok := ContractFor(name); !ok {
			t.Fatalf("%s is not registered", name)
		}
	}
}

func TestActionRegistryRefusesDuplicateAndIncompatible(t *testing.T) {
	run := func(context.Context, Config, Resource, Request, string, bool) (json.RawMessage, error) {
		return nil, nil
	}
	one := descriptor{kind: "repo", name: "git.head", description: "d", payloadSchema: `{}`, run: run}
	if _, err := register(one, one); !errors.Is(err, points.ErrDuplicate) {
		t.Fatalf("duplicate = %v", err)
	}
	newer := one
	newer.version = ActionsVersion + 1
	if _, err := register(newer); !errors.Is(err, points.ErrIncompatible) {
		t.Fatalf("incompatible = %v", err)
	}
	broken := one
	broken.run = nil
	if _, err := register(broken); !errors.Is(err, points.ErrInvalid) {
		t.Fatalf("invalid = %v", err)
	}
}

// The workspace list moved from a literal into the registry; peers must see
// the same names in the same order.
func TestWorkspaceCapabilitiesAreUnchanged(t *testing.T) {
	got := ResourceCapabilities(Resource{ID: "r", Kind: "agent", Workspace: "ws-1"})
	want := []string{"agent.handoff", "agent.result", "agent.status", "thread.comment", "thread.read"}
	if !slices.Equal(got, want) {
		t.Fatalf("workspace capabilities = %v", got)
	}
}
