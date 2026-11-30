package contributions

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVersionRanges(t *testing.T) {
	for _, c := range []struct {
		version, rng string
		want         bool
	}{
		{"1.4.0", "^1.0", true}, {"2.0.0", "^1.0", false}, {"0.9.9", "^1.0", false},
		{"0.2.5", "^0.2", true}, {"0.3.0", "^0.2", false}, {"0.0.3", "^0.0.3", true}, {"0.0.4", "^0.0.3", false},
		{"1.2.9", "~1.2", true}, {"1.3.0", "~1.2", false},
		{"1.2.3", "1.2.3", true}, {"1.2.4", "1.2.3", false}, {"1.2.3-beta", "1.2.3", true}, {"1.2.3+mac", "^1.2", true},
		{"3.0.0", ">=1.2.3", true}, {"1.2.2", ">=1.2.3", false},
		{"anything", "*", true}, {"build-7", "^1.0", false},
	} {
		if got := Satisfies(c.version, c.rng); got != c.want {
			t.Errorf("Satisfies(%q, %q) = %v, want %v", c.version, c.rng, got, c.want)
		}
	}
	for _, bad := range []string{"", "^", "1.x", "1.2.3.4", ">1.0", "^-1", "latest", "1..2"} {
		if CheckRange(bad) == nil {
			t.Errorf("CheckRange(%q) accepted it", bad)
		}
	}
}

// The plan's acceptance check for item 6.12: plugin B contributes to plugin
// A's point; removing A disables B's entry and the registry says which
// plugin it needs.
func TestThirdPartyPointTakesContributionsFromPluginsThatRequireIt(t *testing.T) {
	r := New()
	a := Owner{ID: "acme.auth", Version: "1.2.0"}
	b := Owner{ID: "acme.jira", Version: "3.0.0"}
	point := Point{ID: "acme.auth.providers", Version: 1, Schema: json.RawMessage(
		`{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`)}
	entry := map[string][]json.RawMessage{"acme.auth.providers": values(`{"id":"jira"}`)}
	requires := map[string]string{"acme.auth": "^1.0"}

	// B first: its entry waits, and names the plugin it needs.
	if _, err := r.PutRequiring(b, entry, requires); err != nil {
		t.Fatal(err)
	}
	if p := r.Problems(b.ID); len(p) != 1 || !p[0].Waiting || p[0].Needs != "acme.auth" || !strings.Contains(p[0].Reason, "needs plugin acme.auth ^1.0") {
		t.Fatalf("before A: %+v", p)
	}
	mustDeclare(t, r, a, point)
	if got := published(r); len(got) != 1 || !strings.HasPrefix(got[0], "acme.auth.providers acme.jira ") {
		t.Fatalf("after A declares: %q %+v", got, r.Problems(b.ID))
	}

	// Removing A holds B's entry back again and says which plugin it needs.
	r.Remove(a.ID)
	if got := published(r); len(got) != 0 {
		t.Fatalf("after A is removed: %q", got)
	}
	if p := r.Problems(b.ID); len(p) != 1 || !p[0].Waiting || p[0].Needs != "acme.auth" {
		t.Fatalf("after A is removed: %+v", p)
	}
	mustDeclare(t, r, a, point)
	if got := published(r); len(got) != 1 {
		t.Fatalf("after A returns: %q", got)
	}

	// A version outside the range holds the entry back, then releases it.
	mustPut(t, r, Owner{ID: a.ID, Version: "2.0.0"}, nil)
	if p := r.Problems(b.ID); len(p) != 1 || p[0].Waiting || p[0].Needs != "acme.auth" || !strings.Contains(p[0].Reason, "version 2.0.0 is enabled") {
		t.Fatalf("A at 2.0.0: %+v", p)
	}
	mustPut(t, r, Owner{ID: a.ID, Version: "1.9.0"}, nil)
	if got := published(r); len(got) != 1 {
		t.Fatalf("A at 1.9.0: %q %+v", got, r.Problems(b.ID))
	}
}

func TestThirdPartyPointRefusesContributorsThatDoNotRequireIt(t *testing.T) {
	r := New()
	a := Owner{ID: "acme.auth", Version: "1.0.0"}
	mustDeclare(t, r, a, Point{ID: "acme.auth.providers", Version: 1, Schema: json.RawMessage(`{"type":"object"}`)})
	mustPut(t, r, Owner{ID: "acme.other", Version: "1"}, map[string][]json.RawMessage{"acme.auth.providers": values(`{"id":"x"}`)})
	if p := r.Problems("acme.other"); len(p) != 1 || p[0].Waiting || !strings.Contains(p[0].Reason, "requires.plugins does not name") {
		t.Fatalf("problems %+v", p)
	}
	if got := published(r); len(got) != 0 {
		t.Fatalf("published %q", got)
	}
	// A system point needs no requires entry, and a plugin's own point takes
	// its own entries.
	mustDeclare(t, r, Owner{ID: "acme.inbox", Version: "1", System: true}, Point{ID: "acme.inbox.kinds", Version: 1, Schema: json.RawMessage(`{"type":"object"}`)})
	mustPut(t, r, Owner{ID: "acme.third", Version: "1"}, map[string][]json.RawMessage{"acme.inbox.kinds": values(`{"id":"y"}`)})
	mustPut(t, r, a, map[string][]json.RawMessage{"acme.auth.providers": values(`{"id":"own"}`)})
	if got := published(r); len(got) != 2 {
		t.Fatalf("published %q", got)
	}
	// A third party cannot take a system plugin's ID, and a bad range or a
	// self-requirement refuses the call.
	if _, err := r.Declare(Owner{ID: "acme.inbox", Version: "1"}, nil); err == nil {
		t.Fatal("a third party declared under a system plugin's ID")
	}
	for _, requires := range []map[string]string{{"acme.auth": "latest"}, {"acme.other": "*"}} {
		if _, err := r.PutRequiring(Owner{ID: "acme.other", Version: "1"}, nil, requires); err == nil {
			t.Fatalf("requires %v accepted", requires)
		}
	}
}
