package control

import (
	"sync"

	"agentcommander.network/pilot/internal/registry"
)

// Contract versions of the control plane's two extension points.
const (
	SelectionVersion = 1
	TransportVersion = 1
)

// Default implementation names, used until a relay setting names another.
const (
	DefaultSelection = "addressed"
	DefaultTransport = "long-poll"
)

// Selection checks a submission's children before the relay records any of
// them. The core still verifies each child's grant, device and expiry.
type Selection func(children []Addressed) error

// Transport wakes a device's waiting inbox read when a child is routed to it.
type Transport interface {
	Watch(device string) (wake <-chan struct{}, done func())
	Wake(device string)
}

// Selections lists the built-in selection strategies.
func Selections() []registry.Entry[Selection] {
	return []registry.Entry[Selection]{{Name: DefaultSelection, Version: SelectionVersion, Impl: addressedSelection}}
}

// Transports lists the built-in device transports. Each call returns new
// instances, because a transport holds the waiting reads of one edge.
func Transports() []registry.Entry[func() Transport] {
	return []registry.Entry[func() Transport]{{Name: DefaultTransport, Version: TransportVersion, Impl: newLongPoll}}
}

// addressedSelection is the pilot's rule: the sender names every child, and
// no two children share an ID or a resource and action.
func addressedSelection(children []Addressed) error {
	ids := map[string]bool{}
	slots := map[[2]string]bool{}
	for _, c := range children {
		key := [2]string{c.Resource, c.Action}
		if !validChild(c) || ids[c.ID] || slots[key] {
			return bad("invalid or duplicate addressed child")
		}
		ids[c.ID] = true
		slots[key] = true
	}
	return nil
}

// longPoll releases inbox reads that wait on this edge.
type longPoll struct {
	mu      sync.Mutex
	waiters map[string]map[chan struct{}]struct{}
}

func newLongPoll() Transport { return &longPoll{waiters: make(map[string]map[chan struct{}]struct{})} }

func (l *longPoll) Wake(device string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for c := range l.waiters[device] {
		close(c)
	}
	delete(l.waiters, device)
}

func (l *longPoll) Watch(device string) (<-chan struct{}, func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := make(chan struct{})
	if l.waiters[device] == nil {
		l.waiters[device] = make(map[chan struct{}]struct{})
	}
	l.waiters[device][c] = struct{}{}
	return c, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.waiters[device], c)
		if len(l.waiters[device]) == 0 {
			delete(l.waiters, device)
		}
	}
}
