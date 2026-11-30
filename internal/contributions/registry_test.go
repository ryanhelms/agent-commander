package contributions

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	pluginapi "agentcommander/plugin-api"
)

func values(raw ...string) []json.RawMessage {
	out := make([]json.RawMessage, len(raw))
	for i, r := range raw {
		out[i] = json.RawMessage(r)
	}
	return out
}

var dusk = Owner{ID: "acme.dusk", Version: "1.0.0"}

// theme is a themes entry that matches the contract schema.
func theme(id string) string {
	return `{"id":"` + id + `","title":"Dusk","file":"dusk.json"}`
}

func TestPutReplaceAndRemoveAdvanceTheRevision(t *testing.T) {
	r := New()
	if s := r.Snapshot(); s.Revision != 0 || s.Contributions == nil || len(s.Contributions) != 0 {
		t.Fatalf("new registry: %+v", s)
	}
	rev, err := r.Put(dusk, map[string][]json.RawMessage{"themes": values(`{"id": "acme.dusk.theme", "title": "Dusk", "file": "dusk.json"}`)})
	if err != nil || rev != 1 {
		t.Fatalf("put: %d %v", rev, err)
	}
	// The same set again is not a change.
	if rev, _ := r.Put(dusk, map[string][]json.RawMessage{"themes": values(theme("acme.dusk.theme"))}); rev != 1 {
		t.Fatalf("an unchanged put advanced the revision to %d", rev)
	}
	// A new version with the same values is a change.
	if rev, _ := r.Put(Owner{ID: dusk.ID, Version: "1.1.0"}, map[string][]json.RawMessage{"themes": values(theme("acme.dusk.theme"))}); rev != 2 {
		t.Fatalf("a new version: revision %d", rev)
	}
	got := r.Snapshot()
	want := pluginapi.Contribution{Point: "themes", Owner: "acme.dusk", OwnerVersion: "1.1.0", Value: json.RawMessage(theme("acme.dusk.theme"))}
	if len(got.Contributions) != 1 || got.Contributions[0].OwnerVersion != want.OwnerVersion || string(got.Contributions[0].Value) != string(want.Value) {
		t.Fatalf("snapshot: %+v", got)
	}
	if rev, removed := r.Remove(dusk.ID); !removed || rev != 3 {
		t.Fatalf("remove: %d %t", rev, removed)
	}
	if rev, removed := r.Remove(dusk.ID); removed || rev != 3 {
		t.Fatalf("second remove: %d %t", rev, removed)
	}
	// An empty put removes nothing that is not there.
	if rev, _ := r.Put(dusk, nil); rev != 3 {
		t.Fatalf("empty put: %d", rev)
	}
}

func TestPutRefusesAMalformedRegistrationWhole(t *testing.T) {
	r := New()
	for name, c := range map[string]struct {
		owner   Owner
		byPoint map[string][]json.RawMessage
	}{
		"undotted owner": {Owner{ID: "acme", Version: "1"}, nil},
		"no version":     {Owner{ID: "acme.x"}, nil},
		"bad point":      {dusk, map[string][]json.RawMessage{"Themes": values(`{}`)}},
		"not JSON":       {dusk, map[string][]json.RawMessage{"themes": values(`{}`, `{`)}},
		"not an object":  {dusk, map[string][]json.RawMessage{"themes": values(`{}`, `"x"`)}},
	} {
		if _, err := r.Put(c.owner, c.byPoint); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if s := r.Snapshot(); s.Revision != 0 || len(s.Contributions) != 0 {
		t.Fatalf("a refused put changed the registry: %+v", s)
	}
}

func TestSnapshotOrderAndIsolation(t *testing.T) {
	r := New()
	two := Owner{ID: "acme.two", Version: "2", System: true}
	mustDeclare(t, r, two, Point{ID: "acme.two.actions", Version: 1, Schema: json.RawMessage(`{"type":"object"}`)})
	mustPut(t, r, Owner{ID: "zeta.one", Version: "1"}, map[string][]json.RawMessage{"themes": values(`{"id":"n1","title":"t","file":"f"}`)})
	mustPut(t, r, two, map[string][]json.RawMessage{
		"themes":   values(`{"id":"n3","title":"t","file":"f"}`, `{"id":"n2","title":"t","file":"f"}`),
		"commands": values(`{"id":"n0","title":"t"}`), "acme.two.actions": values(`{"n":9}`),
	})
	s := r.Snapshot()
	var order []string
	for _, c := range s.Contributions {
		order = append(order, c.Point+" "+c.Owner+" "+string(c.Value))
	}
	want := []string{
		`acme.two.actions acme.two {"n":9}`, `commands acme.two {"id":"n0","title":"t"}`,
		`themes acme.two {"id":"n3","title":"t","file":"f"}`, `themes acme.two {"id":"n2","title":"t","file":"f"}`,
		`themes zeta.one {"id":"n1","title":"t","file":"f"}`,
	}
	if len(order) != len(want) {
		t.Fatalf("order %q", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order %q, want %q", order, want)
		}
	}
	if !s.Contributions[0].System || s.Contributions[4].System {
		t.Fatal("system flag not carried")
	}
	s.Contributions[0].Value[1] = 'X'
	if again := r.Snapshot(); string(again.Contributions[0].Value) != `{"n":9}` {
		t.Fatalf("changing a snapshot changed the registry: %s", again.Contributions[0].Value)
	}
}

// A subscriber that never reads holds up no writer; one that reads late gets
// one wake and the current snapshot.
func TestSubscribersNeverBlockWriters(t *testing.T) {
	r := New()
	wake, cancel := r.Subscribe()
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 1000 {
			owner := Owner{ID: "acme.dusk", Version: "1"}
			mustPut(t, r, owner, map[string][]json.RawMessage{"themes": values(theme("n" + string(rune('0'+i%10))))})
			r.Remove(owner.ID)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("writers blocked on a subscriber that does not read")
	}
	<-wake
	select {
	case <-wake:
		t.Fatal("wakes did not coalesce")
	default:
	}
	if s := r.Snapshot(); s.Revision != 2000 || len(s.Contributions) != 0 {
		t.Fatalf("final snapshot %+v", s)
	}
	cancel()
	mustPut(t, r, dusk, map[string][]json.RawMessage{"themes": values(theme("x"))})
	select {
	case <-wake:
		t.Fatal("a cancelled subscription was woken")
	default:
	}
}

func TestConcurrentUse(t *testing.T) {
	r := New()
	var wg sync.WaitGroup
	for _, id := range []string{"acme.a", "acme.b", "acme.c", "acme.d"} {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 200 {
				mustPut(t, r, Owner{ID: id, Version: "1"}, map[string][]json.RawMessage{"themes": values(theme(id))})
				r.Remove(id)
			}
		}()
		go func() {
			defer wg.Done()
			wake, cancel := r.Subscribe()
			defer cancel()
			for range 200 {
				select {
				case <-wake:
				default:
				}
				_ = r.Snapshot()
			}
		}()
	}
	wg.Wait()
	if s := r.Snapshot(); s.Revision != 1600 || len(s.Contributions) != 0 {
		t.Fatalf("final snapshot %+v", s)
	}
}

func mustPut(t *testing.T, r *Registry, owner Owner, byPoint map[string][]json.RawMessage) {
	t.Helper()
	if _, err := r.Put(owner, byPoint); err != nil {
		t.Error(err)
	}
}

func TestIsSystemNamesOnlySystemOwners(t *testing.T) {
	r := New()
	if _, err := r.Put(Owner{ID: "commander.linear", Version: "1", System: true}, map[string][]json.RawMessage{"acme.point": {json.RawMessage(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Put(Owner{ID: "acme.jira", Version: "1"}, map[string][]json.RawMessage{"acme.point": {json.RawMessage(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Put(Owner{ID: "commander.linear", Version: "9"}, map[string][]json.RawMessage{"acme.point": {json.RawMessage(`{}`)}}); err == nil {
		t.Fatal("a third party took a system plugin's ID")
	}
	if !r.IsSystem("commander.linear") || r.IsSystem("acme.jira") || r.IsSystem("acme.gone") {
		t.Fatal("IsSystem")
	}
}
