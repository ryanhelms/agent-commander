package contributions

import (
	"encoding/json"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
)

var (
	inbox     = Owner{ID: "acme.inbox", Version: "1.0.0", System: true}
	mail      = Owner{ID: "acme.mail", Version: "2.0.0"}
	kindsID   = "acme.inbox.request_kinds"
	kindsJSON = `{
		"type": "object",
		"required": ["id", "urgency"],
		"additionalProperties": false,
		"properties": {
			"id": {"type": "string"},
			"urgency": {"enum": ["low", "high"]}
		}
	}`
	kinds = Point{ID: kindsID, Version: 1, Schema: json.RawMessage(kindsJSON)}
)

func mustDeclare(t *testing.T, r *Registry, owner Owner, points ...Point) int {
	t.Helper()
	rev, err := r.Declare(owner, points)
	if err != nil {
		t.Fatal(err)
	}
	return rev
}

func published(r *Registry) []string {
	var out []string
	for _, c := range r.Snapshot().Contributions {
		out = append(out, c.Point+" "+c.Owner+" "+string(c.Value))
	}
	return out
}

// The plan's acceptance check for item 1.4: an invalid contribution is
// refused with the schema error, and the owner's other entries stay.
func TestInvalidContributionIsRefusedWithTheSchemaError(t *testing.T) {
	r := New()
	mustDeclare(t, r, inbox, kinds)
	_, err := r.Put(mail, map[string][]json.RawMessage{
		kindsID:  values(`{"id":"a","urgency":"low"}`, `{"id":"b"}`, `{"id":"c","urgency":"high"}`),
		"themes": values(theme("acme.mail.dark")),
	})
	if err != nil {
		t.Fatalf("a schema refusal failed the whole put: %v", err)
	}
	want := []string{
		kindsID + ` acme.mail {"id":"a","urgency":"low"}`,
		kindsID + ` acme.mail {"id":"c","urgency":"high"}`,
		`themes acme.mail ` + theme("acme.mail.dark"),
	}
	if got := published(r); !slices.Equal(got, want) {
		t.Fatalf("published %q, want %q", got, want)
	}
	problems := r.Problems(mail.ID)
	if len(problems) != 1 {
		t.Fatalf("problems %+v", problems)
	}
	p := problems[0]
	if p.Point != kindsID || p.Entry != 1 || p.Waiting || !strings.Contains(p.Reason, "urgency") {
		t.Fatalf("problem %+v does not carry the schema error", p)
	}
	if !strings.Contains(p.String(), kindsID+" entry 1: ") {
		t.Fatalf("problem text %q", p)
	}
}

// Kernel points use the same check, against their contract schemas.
func TestKernelEntryIsRefusedWithTheContractError(t *testing.T) {
	r := New()
	mustPut(t, r, mail, map[string][]json.RawMessage{
		"themes":   values(`{"id":"acme.mail.dark","title":"Dark"}`, theme("acme.mail.light")),
		"commands": values(`{"id":"acme.mail.open","title":"Open","colour":"red"}`),
	})
	if got := published(r); !slices.Equal(got, []string{`themes acme.mail ` + theme("acme.mail.light")}) {
		t.Fatalf("published %q", got)
	}
	problems := r.Problems(mail.ID)
	if len(problems) != 2 || problems[0].Point != "commands" || !strings.Contains(problems[0].Reason, "colour") ||
		problems[1].Point != "themes" || problems[1].Entry != 0 || !strings.Contains(problems[1].Reason, "file") {
		t.Fatalf("problems %+v", problems)
	}
}

// An entry for a point nobody declared waits; declaring the point publishes
// it, and removing the declaring plugin puts it back to waiting.
func TestEntryForAnUndeclaredPointWaits(t *testing.T) {
	r := New()
	rev, _ := r.Put(mail, map[string][]json.RawMessage{kindsID: values(`{"id":"a","urgency":"low"}`)})
	if got := published(r); len(got) != 0 {
		t.Fatalf("an undeclared point published %q", got)
	}
	if p := r.Problems(mail.ID); len(p) != 1 || !p[0].Waiting || p[0].Point != kindsID {
		t.Fatalf("problems %+v", p)
	}
	wake, cancel := r.Subscribe()
	defer cancel()
	if next := mustDeclare(t, r, inbox, kinds); next != rev+1 {
		t.Fatalf("declare: revision %d after %d", next, rev)
	}
	select {
	case <-wake:
	default:
		t.Fatal("declaring a point woke no subscriber")
	}
	if got := published(r); len(got) != 1 || r.Problems(mail.ID) != nil {
		t.Fatalf("after declare: %q %+v", got, r.Problems(mail.ID))
	}
	// The same declarations again are not a change.
	if again := mustDeclare(t, r, inbox, kinds); again != rev+1 {
		t.Fatalf("an unchanged declare advanced the revision to %d", again)
	}
	if _, removed := r.Remove(inbox.ID); !removed {
		t.Fatal("the declaring owner was not held")
	}
	if p := r.Problems(mail.ID); len(published(r)) != 0 || len(p) != 1 || !p[0].Waiting {
		t.Fatalf("after the owner left: %q %+v", published(r), p)
	}
}

// A changed schema checks every other owner's entries again.
func TestChangedSchemaChecksEntriesAgain(t *testing.T) {
	r := New()
	mustDeclare(t, r, inbox, kinds)
	mustPut(t, r, mail, map[string][]json.RawMessage{kindsID: values(`{"id":"a","urgency":"low"}`)})
	stricter := Point{ID: kindsID, Version: 2, Schema: json.RawMessage(`{"type":"object","required":["verbs"]}`)}
	mustDeclare(t, r, inbox, stricter)
	if p := r.Problems(mail.ID); len(published(r)) != 0 || len(p) != 1 || !strings.Contains(p[0].Reason, "verbs") {
		t.Fatalf("after the stricter schema: %q %+v", published(r), p)
	}
	// Withdrawing every point keeps the owner's own entries.
	mustPut(t, r, inbox, map[string][]json.RawMessage{"themes": values(theme("acme.inbox.t"))})
	mustDeclare(t, r, inbox)
	if got := published(r); len(got) != 1 || !strings.HasPrefix(got[0], "themes acme.inbox") {
		t.Fatalf("published %q", got)
	}
}

func TestDeclareRefusesAMalformedPointWhole(t *testing.T) {
	r := New()
	mustDeclare(t, r, Owner{ID: "acme.inbox.kinds", Version: "1", System: true}, Point{ID: "acme.inbox.kinds.sub", Version: 1, Schema: json.RawMessage(`{"type":"object"}`)})
	rev := r.Revision()
	object := json.RawMessage(`{"type":"object"}`)
	big := json.RawMessage(`{"type":"object","description":"` + strings.Repeat("x", maxSchemaBytes) + `"}`)
	for name, c := range map[string]struct {
		owner  Owner
		points []Point
		want   string
	}{
		"third party outside its ID": {mail, []Point{{ID: "acme.inbox.extra", Version: 1, Schema: object}}, "must start with the plugin ID"},
		"bad owner":                  {Owner{ID: "acme", Version: "1", System: true}, nil, "not a plugin ID"},
		"malformed name":             {inbox, []Point{{ID: "Wall Tiles", Version: 1, Schema: object}}, "lowercase"},
		"kernel namespace":           {Owner{ID: "nav.extra", Version: "1", System: true}, []Point{{ID: "nav.extra.rows", Version: 1, Schema: object}}, "kernel"},
		"kernel name":                {inbox, []Point{{ID: "themes", Version: 1, Schema: object}}, "kernel"},
		"single word":                {inbox, []Point{{ID: "harnesses", Version: 1, Schema: object}}, "dotted"},
		"no version":                 {inbox, []Point{{ID: kindsID, Schema: object}}, "version"},
		"too big":                    {inbox, []Point{{ID: kindsID, Version: 1, Schema: big}}, "exceeds"},
		"not JSON":                   {inbox, []Point{{ID: kindsID, Version: 1, Schema: json.RawMessage(`{`)}}, "not JSON"},
		"not an object":              {inbox, []Point{{ID: kindsID, Version: 1, Schema: json.RawMessage(`{"type":"string"}`)}}, "JSON object"},
		"external ref": {inbox, []Point{{ID: kindsID, Version: 1, Schema: json.RawMessage(
			`{"type":"object","properties":{"id":{"$ref":"https://example.com/id.schema.json"}}}`)}}, "self-contained"},
		"repeated":     {inbox, []Point{kinds, kinds}, "twice"},
		"someone else": {inbox, []Point{{ID: "acme.inbox.kinds.sub", Version: 1, Schema: object}}, "declared by acme.inbox.kinds"},
	} {
		_, err := r.Declare(c.owner, c.points)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if r.Revision() != rev {
		t.Fatal("a refused declare changed the registry")
	}
	// A reference inside the schema is self-contained.
	local := Point{ID: kindsID, Version: 1, Schema: json.RawMessage(
		`{"type":"object","$defs":{"kind":{"type":"string"}},"properties":{"id":{"$ref":"#/$defs/kind"}}}`)}
	mustDeclare(t, r, inbox, local)
	mustPut(t, r, mail, map[string][]json.RawMessage{kindsID: values(`{"id":"a"}`, `{"id":1}`)})
	if p := r.Problems(mail.ID); len(published(r)) != 1 || len(p) != 1 || p[0].Entry != 1 {
		t.Fatalf("local ref: %q %+v", published(r), p)
	}
	// A third-party owner cannot take a system plugin's ID.
	if _, err := r.Put(Owner{ID: "acme.inbox.kinds", Version: "1"}, map[string][]json.RawMessage{"themes": values(theme("x"))}); err == nil {
		t.Fatal("a third-party put under a system plugin's ID was accepted")
	}
}

// The kernel table names the same schema as each contributes key of the
// manifest contract.
func TestKernelSchemasMatchTheManifestContract(t *testing.T) {
	raw, err := os.ReadFile("../../plugin-api/manifest-v2.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Properties struct {
			Contributes struct {
				Properties map[string]struct {
					Items struct {
						Ref string `json:"$ref"`
					} `json:"items"`
				} `json:"properties"`
			} `json:"contributes"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for key, p := range manifest.Properties.Contributes.Properties {
		want[key] = strings.TrimSuffix(path.Base(p.Items.Ref), ".schema.json")
	}
	if !maps.Equal(kernelSchemas, want) {
		t.Fatalf("kernel schemas %v, manifest contract %v", kernelSchemas, want)
	}
}
