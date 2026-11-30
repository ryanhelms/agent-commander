// Package events is the service's topic-based event bus: a
// Publish-Subscribe Channel where each subscription names the topics it
// wants, may select among them, and may redact what it receives.
//
// Delivery never blocks a publisher. Each subscription has its own bounded
// buffer, and an event that finds the buffer full is dropped for that
// subscription only. A subscriber that must not miss a change uses the event
// as a wake and then reads the current state, as the console stream does.
package events

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// The same grammar as topic and topicPattern in plugin-api/common.schema.json.
var (
	topicRule   = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)*$`)
	patternRule = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)*(\.\*)?$`)
)

const maxTopicLength = 128

// Event is one published fact. Payload is optional JSON and is shared by
// every subscriber that receives the event unchanged; treat it as read-only.
type Event struct {
	Topic   string
	Payload json.RawMessage
}

// Filter decides whether a subscription receives an event and what it sees.
// It returns false to skip the event (Selective Consumer), or the event to
// deliver, which may carry a reduced payload (Content Filter). It receives
// its own copy of the payload. It runs while the bus is locked, so it must be
// fast and must not call back into the bus or take a lock its publisher holds.
type Filter func(Event) (Event, bool)

// Subscription describes what one subscriber receives.
type Subscription struct {
	// Pattern is a topic, or a prefix ending in ".*". "run.*" matches
	// "run.closed" and "run.worker.added", but not "run".
	Pattern string
	// Buffer is how many undelivered events the subscription holds before
	// it drops new ones. Zero means one, which coalesces wakes.
	Buffer int
	// Filter is optional; nil delivers every matching event unchanged.
	Filter Filter
}

type subscriber struct {
	exact, prefix string
	filter        Filter
	out           chan Event
}

// Bus fans published events out to matching subscriptions.
type Bus struct {
	mu   sync.Mutex
	subs map[*subscriber]struct{}
}

// New returns an empty bus.
func New() *Bus { return &Bus{subs: map[*subscriber]struct{}{}} }

// Subscribe registers a subscription and returns its channel and a function
// that ends it. The channel is never closed. It refuses a malformed pattern.
func (b *Bus) Subscribe(s Subscription) (<-chan Event, func(), error) {
	if len(s.Pattern) > maxTopicLength || !patternRule.MatchString(s.Pattern) {
		return nil, nil, fmt.Errorf("events: invalid topic pattern %q", s.Pattern)
	}
	sub := &subscriber{filter: s.Filter, out: make(chan Event, max(1, s.Buffer))}
	if prefix, ok := strings.CutSuffix(s.Pattern, "*"); ok {
		sub.prefix = prefix
	} else {
		sub.exact = s.Pattern
	}
	b.mu.Lock()
	b.subs[sub] = struct{}{}
	b.mu.Unlock()
	var once sync.Once
	return sub.out, func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, sub)
			b.mu.Unlock()
		})
	}, nil
}

// Publish delivers the event to every matching subscription without
// waiting. It refuses a malformed topic.
func (b *Bus) Publish(e Event) error {
	if len(e.Topic) > maxTopicLength || !topicRule.MatchString(e.Topic) {
		return fmt.Errorf("events: invalid topic %q", e.Topic)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for sub := range b.subs {
		if !sub.matches(e.Topic) {
			continue
		}
		delivered := e
		if sub.filter != nil {
			view := e
			if e.Payload != nil {
				view.Payload = bytes.Clone(e.Payload)
			}
			var ok bool
			if delivered, ok = sub.filter(view); !ok {
				continue
			}
		}
		select {
		case sub.out <- delivered:
		default: // Full: this subscription misses the event; others still get it.
		}
	}
	return nil
}

func (s *subscriber) matches(topic string) bool {
	if s.prefix != "" {
		return strings.HasPrefix(topic, s.prefix)
	}
	return topic == s.exact
}
