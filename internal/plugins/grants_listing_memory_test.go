package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"agentcommander/internal/toolregistry"
)

// Snapshot enumeration is diagnostic only. It must retain the source bytes and
// include legacy numeric entries without interpreting them as new authority.
func TestGrantsSnapshotListsNumericVersionsMemory(t *testing.T) {
	raw := []byte(`{"projects":[{"path":"/first/../first","tools":{"fixture.zero":0,"fixture.object":{"version":2,"settings":{"team_ids":["team-a"]}},"fixture.unknown":9,"fixture.bad":"1","fixture.numeric":1,"fixture.negative":-1,"fixture.null":null,"fixture.invalid":{},"fixture.boolean":true}},{"path":"/second","tools":{"fixture.z":3,"fixture.a":2}}]}`)
	original := bytes.Clone(raw)
	got, err := GrantsSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []ProjectGrant{
		{Project: "/first", Tool: "fixture.numeric", Version: 1},
		{Project: "/first", Tool: "fixture.object", Version: 2, Settings: json.RawMessage(`{"team_ids":["team-a"]}`)},
		{Project: "/first", Tool: "fixture.unknown", Version: 9},
		{Project: "/second", Tool: "fixture.a", Version: 2},
		{Project: "/second", Tool: "fixture.z", Version: 3},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("grant listing = %#v, want %#v", got, want)
	}
	if !bytes.Equal(raw, original) {
		t.Fatal("grant listing changed input bytes")
	}
}

// The real registry reads only metadata for the existing root directory in
// this test; it does not read a grant file, execute a tool or create anything.
func TestNumericGrantListingMatchesRegistryMemory(t *testing.T) {
	raw := []byte(`{"projects":[{"path":"/","tools":{"fixture.numeric":1,"fixture.unavailable":9}}]}`)
	original := bytes.Clone(raw)
	descriptor := toolregistry.Descriptor{ID: "fixture.numeric", Version: 1, Action: toolregistry.Read, Description: "Synthetic reader", InputSchema: json.RawMessage(`{"type":"object"}`)}
	tool := toolregistry.Tool{Descriptor: descriptor, Run: func(context.Context, toolregistry.Scope, map[string]any) (json.RawMessage, error) {
		t.Fatal("tool should not execute")
		return nil, nil
	}}
	registry, err := toolregistry.LoadSnapshot(raw, tool)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := GrantsSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []ProjectGrant{{Project: "/", Tool: "fixture.numeric", Version: 1}, {Project: "/", Tool: "fixture.unavailable", Version: 9}}
	if !reflect.DeepEqual(listed, want) {
		t.Fatalf("listing = %#v, want %#v", listed, want)
	}
	bound := registry.Grants()
	if len(bound) != 1 || bound[0].Project != "/" || bound[0].Tool != "fixture.numeric" || bound[0].Version != 1 {
		t.Fatalf("bound grants = %#v", bound)
	}
	if !reflect.DeepEqual(registry.UnavailableGrants(), []string{"fixture.unavailable"}) {
		t.Fatalf("unavailable grants = %#v", registry.UnavailableGrants())
	}
	if !bytes.Equal(raw, original) {
		t.Fatal("loading or listing changed input bytes")
	}
}
