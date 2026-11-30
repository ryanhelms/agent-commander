// Package contributions is the service's contribution registry: every
// extension point's entries, each with the plugin that owns it and that
// plugin's version. Owners add and remove their entries while the service
// runs. Readers take a versioned snapshot; subscribers are woken after each
// change and read a fresh snapshot, so a slow reader never holds up a writer
// and never needs the changes it missed.
//
// Every entry is checked against its point's schema: a kernel point's
// contract schema, or the schema the point's owner declared. The snapshot
// publishes only entries that match. The registry keeps the rest, with the
// reason, and Problems reports them; the owner's other entries stay
// published. An entry for a point nobody has declared waits, and is
// published once a system plugin declares that point.
package contributions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"

	pluginapi "agentcommander/plugin-api"
)

// The same rules as plugin-api/contribution.schema.json.
var (
	pointPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)
	ownerPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
)

// Owner is the plugin that registers a set of contributions.
type Owner struct {
	ID      string
	Version string
	// System is true for a plugin compiled into Commander.
	System bool
}

// Registry holds contributions by owner. It is safe for concurrent use.
type Registry struct {
	mu       sync.Mutex
	revision int
	owners   map[string]*set
	points   map[string]declared
	watchers map[chan struct{}]struct{}
}

// set is one owner's registration.
type set struct {
	owner Owner
	// byPoint is every entry the owner put, valid or not.
	byPoint map[string][]json.RawMessage
	// declares lists the points the owner declared, sorted.
	declares []string
	// accepted holds the entries that match their point's schema; problems
	// lists the others.
	accepted map[string][]json.RawMessage
	problems []Problem
}

// New returns an empty registry at revision 0.
func New() *Registry {
	return &Registry{owners: map[string]*set{}, points: map[string]declared{}, watchers: map[chan struct{}]struct{}{}}
}

// Put replaces every contribution of owner with byPoint, keyed by extension
// point, in one change. Entries keep their order within a point. An empty
// byPoint removes the owner. Put returns the revision after the call; it does
// not advance the revision when nothing changes. It refuses the whole call,
// changing nothing, when any point, owner or value is malformed, or when a
// third-party owner uses a system plugin's ID. An entry that does not match
// its point's schema is not a refusal of the call: Put keeps it out of the
// snapshot and Problems reports it.
func (r *Registry) Put(owner Owner, byPoint map[string][]json.RawMessage) (int, error) {
	next, err := normalize(owner, byPoint)
	if err != nil {
		return r.Revision(), err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current := r.owners[owner.ID]
	switch {
	case current == nil && len(next) == 0:
		return r.revision, nil
	case current == nil:
		current = &set{owner: owner}
	case len(current.declares) > 0 && !owner.System:
		return r.revision, fmt.Errorf("%s is a system plugin", owner.ID)
	case current.owner == owner && equal(current.byPoint, next):
		return r.revision, nil
	}
	current.owner, current.byPoint = owner, next
	r.check(current)
	r.store(current)
	r.changed()
	return r.revision, nil
}

// Remove withdraws every contribution and every declared point of the owner
// with this ID. Entries other owners made to its points wait until a plugin
// declares them again. It returns the revision after the call and whether
// the owner had any.
func (r *Registry) Remove(ownerID string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.owners[ownerID]
	if s == nil {
		return r.revision, false
	}
	delete(r.owners, ownerID)
	if len(s.declares) > 0 {
		for _, id := range s.declares {
			delete(r.points, id)
		}
		for _, other := range r.owners {
			r.check(other)
		}
	}
	r.changed()
	return r.revision, true
}

// store keeps the set, or drops it when it holds nothing. The caller holds
// r.mu.
func (r *Registry) store(s *set) {
	if len(s.byPoint) == 0 && len(s.declares) == 0 {
		delete(r.owners, s.owner.ID)
		return
	}
	r.owners[s.owner.ID] = s
}

// Revision is the number of changes since New.
func (r *Registry) Revision() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.revision
}

// Snapshot returns every contribution, sorted by point, then owner, then the
// owner's order. The caller may keep or change it.
func (r *Registry) Snapshot() pluginapi.ContributionSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := pluginapi.ContributionSnapshot{Revision: r.revision, Contributions: []pluginapi.Contribution{}}
	for _, id := range slices.Sorted(maps.Keys(r.owners)) {
		s := r.owners[id]
		for point, values := range s.accepted {
			for _, value := range values {
				out.Contributions = append(out.Contributions, pluginapi.Contribution{
					Point: point, Owner: s.owner.ID, OwnerVersion: s.owner.Version, System: s.owner.System,
					Value: bytes.Clone(value),
				})
			}
		}
	}
	// Owners are already in order and the sort is stable, so this keeps
	// owner order and each owner's own order within a point.
	slices.SortStableFunc(out.Contributions, func(a, b pluginapi.Contribution) int {
		if c := strings.Compare(a.Point, b.Point); c != 0 {
			return c
		}
		return strings.Compare(a.Owner, b.Owner)
	})
	return out
}

// Subscribe returns a channel that receives a value after each change, and a
// function that ends the subscription. Wakes coalesce: a reader that falls
// behind gets one wake, then reads the current Snapshot. Subscribe before
// taking the first snapshot so no change falls between them.
func (r *Registry) Subscribe() (<-chan struct{}, func()) {
	wake := make(chan struct{}, 1)
	r.mu.Lock()
	r.watchers[wake] = struct{}{}
	r.mu.Unlock()
	var once sync.Once
	return wake, func() {
		once.Do(func() {
			r.mu.Lock()
			delete(r.watchers, wake)
			r.mu.Unlock()
		})
	}
}

// changed advances the revision and wakes every subscriber without waiting.
// The caller holds r.mu.
func (r *Registry) changed() {
	r.revision++
	for wake := range r.watchers {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// normalize checks a registration and returns compact copies of its values,
// leaving out points with no entries.
func normalize(owner Owner, byPoint map[string][]json.RawMessage) (map[string][]json.RawMessage, error) {
	if err := checkOwner(owner); err != nil {
		return nil, err
	}
	out := map[string][]json.RawMessage{}
	for point, values := range byPoint {
		if !pointPattern.MatchString(point) || len(point) > 64 {
			return nil, fmt.Errorf("%s: extension point %q is malformed", owner.ID, point)
		}
		for i, value := range values {
			var compact bytes.Buffer
			if err := json.Compact(&compact, value); err != nil {
				return nil, fmt.Errorf("%s: %s entry %d is not JSON: %w", owner.ID, point, i, err)
			}
			if compact.Len() == 0 || compact.Bytes()[0] != '{' {
				return nil, fmt.Errorf("%s: %s entry %d is not a JSON object", owner.ID, point, i)
			}
			out[point] = append(out[point], compact.Bytes())
		}
	}
	return out, nil
}

func checkOwner(owner Owner) error {
	if !ownerPattern.MatchString(owner.ID) || len(owner.ID) > 64 {
		return fmt.Errorf("owner %q is not a plugin ID", owner.ID)
	}
	if owner.Version == "" || len(owner.Version) > 64 {
		return fmt.Errorf("owner %s needs a version of 1 to 64 characters", owner.ID)
	}
	return nil
}

func equal(a, b map[string][]json.RawMessage) bool {
	return maps.EqualFunc(a, b, func(x, y []json.RawMessage) bool {
		return slices.EqualFunc(x, y, func(p, q json.RawMessage) bool { return bytes.Equal(p, q) })
	})
}
