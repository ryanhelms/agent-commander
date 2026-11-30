package contributions

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"

	pluginapi "agentcommander/plugin-api"
)

// maxSchemaBytes caps a declared point's schema, as the manifest caps a
// plugin's settings_schema.
const maxSchemaBytes = 8192

// kernelSchemas names the contract schema for each kernel point, the keys of
// a manifest's contributes. A kernel entry is checked against it the same way
// a plugin-defined point's entry is checked against its owner's schema.
var kernelSchemas = map[string]string{
	"nav.modes":      "nav-mode",
	"nav.groups":     "nav-group",
	"nav.places":     "nav-place",
	"pages":          "page",
	"themes":         "theme",
	"layouts":        "layout",
	"commands":       "command",
	"routes":         "route",
	"events":         "event",
	"tools":          "tool",
	"state.sections": "state-section",
}

// Point is an extension point that a plugin declares for others to
// contribute to.
type Point struct {
	// ID starts with the owner's plugin ID and a dot.
	ID string
	// Version is the point's contract version, from 1.
	Version int
	// Schema is a self-contained JSON Schema for one object entry, at most
	// 8192 bytes.
	Schema json.RawMessage
}

// Problem is one contribution entry the registry holds back from the
// snapshot. The owner's other entries are unaffected.
type Problem struct {
	Point string `json:"point"`
	// Entry is the entry's index in the owner's list for the point.
	Entry  int    `json:"entry"`
	Reason string `json:"reason"`
	// Waiting is true when no plugin has declared the point yet. The entry
	// is published once its owner declares the point and the entry matches.
	Waiting bool `json:"waiting,omitempty"`
}

func (p Problem) String() string {
	return fmt.Sprintf("%s entry %d: %s", p.Point, p.Entry, p.Reason)
}

// declared is a point in the registry's table.
type declared struct {
	owner    string
	version  int
	schema   []byte
	resolved *jsonschema.Resolved
}

// Declare replaces the extension points owner declares, in one change, and
// checks every contribution to an added, changed or withdrawn point again.
// Only a system plugin declares points; third-party points are plan item
// 6.12. It refuses the whole call, changing
// nothing, when any point is malformed or another owner declared it. It
// returns the revision after the call; unchanged declarations do not
// advance it.
func (r *Registry) Declare(owner Owner, points []Point) (int, error) {
	if err := checkOwner(owner); err != nil {
		return r.Revision(), err
	}
	if !owner.System {
		return r.Revision(), fmt.Errorf("%s: only a system plugin declares extension points; third-party extension points are not supported yet", owner.ID)
	}
	next := map[string]declared{}
	for _, p := range points {
		d, err := compilePoint(owner.ID, p)
		if err != nil {
			return r.Revision(), fmt.Errorf("%s: extension point %q: %w", owner.ID, p.ID, err)
		}
		if _, repeated := next[p.ID]; repeated {
			return r.Revision(), fmt.Errorf("%s: extension point %q is declared twice", owner.ID, p.ID)
		}
		next[p.ID] = d
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for id := range next {
		if d, taken := r.points[id]; taken && d.owner != owner.ID {
			return r.revision, fmt.Errorf("%s: extension point %q is declared by %s", owner.ID, id, d.owner)
		}
	}
	current := r.owners[owner.ID]
	if current == nil {
		current = &set{owner: owner}
	}
	if current.owner == owner && r.sameDeclarations(current.declares, next) {
		return r.revision, nil
	}
	for _, id := range current.declares {
		delete(r.points, id)
	}
	maps.Copy(r.points, next)
	current.owner, current.declares = owner, slices.Sorted(maps.Keys(next))
	r.store(current)
	for _, s := range r.owners {
		r.check(s)
	}
	r.changed()
	return r.revision, nil
}

// Problems lists the entries of the owner with this ID that the registry
// holds back, sorted by point and entry. It is empty when every entry is
// published.
func (r *Registry) Problems(ownerID string) []Problem {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.owners[ownerID]; s != nil {
		return slices.Clone(s.problems)
	}
	return nil
}

func compilePoint(ownerID string, p Point) (declared, error) {
	switch {
	// System plugins use the design's catalog names, such as wall.tiles.
	// Third-party points (item 6.12) must also start with their plugin's ID.
	case !pointPattern.MatchString(p.ID) || len(p.ID) > 64:
		return declared{}, errors.New("the ID must be a lowercase name of at most 64 characters")
	case kernelSchemas[p.ID] != "" || strings.HasPrefix(p.ID, "nav.") || strings.HasPrefix(p.ID, "state."):
		return declared{}, errors.New("the kernel owns this name")
	// A manifest's contributes keys outside the kernel's are dotted, so an
	// undotted point could never receive a third-party entry.
	case !strings.Contains(p.ID, "."):
		return declared{}, errors.New("the ID must be dotted, such as harnesses.entries; single-word names belong to the kernel")
	case p.Version < 1:
		return declared{}, errors.New("the version must be 1 or more")
	case len(p.Schema) > maxSchemaBytes:
		return declared{}, fmt.Errorf("the schema exceeds %d bytes", maxSchemaBytes)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, p.Schema); err != nil {
		return declared{}, fmt.Errorf("the schema is not JSON: %w", err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(compact.Bytes(), &schema); err != nil || schema.Type != "object" {
		return declared{}, errors.New("the schema must describe a JSON object")
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return declared{}, fmt.Errorf("the schema must be self-contained: %w", err)
	}
	return declared{owner: ownerID, version: p.Version, schema: compact.Bytes(), resolved: resolved}, nil
}

// sameDeclarations reports whether next declares exactly the points in ids,
// with the versions and schemas already in the table. The caller holds r.mu.
func (r *Registry) sameDeclarations(ids []string, next map[string]declared) bool {
	return len(ids) == len(next) && !slices.ContainsFunc(ids, func(id string) bool {
		n, held := next[id]
		return !held || r.points[id].version != n.version || !bytes.Equal(r.points[id].schema, n.schema)
	})
}

// schemaFor returns the schema an entry of point must match, or a reason it
// cannot be checked. The caller holds r.mu.
func (r *Registry) schemaFor(point string) (*jsonschema.Resolved, *Problem) {
	if name := kernelSchemas[point]; name != "" {
		resolved, err := pluginapi.Schema(name)
		if err != nil {
			return nil, &Problem{Reason: "the contract schema does not load: " + err.Error()}
		}
		return resolved, nil
	}
	if d, held := r.points[point]; held {
		return d.resolved, nil
	}
	return nil, &Problem{Reason: "no plugin declares this extension point", Waiting: true}
}

// check sorts the set's entries into those it publishes and those it holds
// back. The caller holds r.mu.
func (r *Registry) check(s *set) {
	s.accepted, s.problems = map[string][]json.RawMessage{}, nil
	for _, point := range slices.Sorted(maps.Keys(s.byPoint)) {
		schema, refused := r.schemaFor(point)
		for i, value := range s.byPoint[point] {
			if refused == nil {
				var document any
				err := json.Unmarshal(value, &document)
				if err == nil {
					err = schema.Validate(document)
				}
				if err == nil {
					s.accepted[point] = append(s.accepted[point], value)
					continue
				}
				s.problems = append(s.problems, Problem{Point: point, Entry: i, Reason: "does not match the point's schema: " + err.Error()})
				continue
			}
			p := *refused
			p.Point, p.Entry = point, i
			s.problems = append(s.problems, p)
		}
	}
}
