package service

import (
	"context"
	"log"
	"sync"
	"time"

	"agentcommander/internal/events"
	"agentcommander/internal/plugins"
)

// pluginTopics are the kernel topics a plugin may receive at all, whatever
// it declares. Each carries no payload, and delivery removes any payload
// anyway, so a topic added here later needs its own redacting filter before
// it may carry data. workspace.output stays kernel-only: it fires for every
// chunk of worker output, and its timing alone describes what a worker or a
// person at a terminal is doing.
var pluginTopics = map[string]bool{
	topicWorkspaceChanged: true,
}

// pluginEventDeadline bounds one delivery, including a process start.
const pluginEventDeadline = 10 * time.Second

// pluginEvents keeps one event bus subscription per bound plugin version
// that subscribes to a topic: a Publish-Subscribe Channel with a Selective
// Consumer (the plugin's consented capabilities and the kernel's allowlist)
// and a Content Filter that removes every payload.
type pluginEvents struct {
	bus  *events.Bus
	host *plugins.Host

	mu   sync.Mutex
	subs map[string]func() // by plugin ID, version and digest
}

func newPluginEvents(bus *events.Bus, host *plugins.Host) *pluginEvents {
	return &pluginEvents{bus: bus, host: host, subs: map[string]func(){}}
}

// pluginEventFilter is the check every event passes before it reaches the
// plugin. It only reads what was built before it, so the bus may call it
// under its lock while a publisher holds the service lock.
func pluginEventFilter(receives func(string) bool) events.Filter {
	return func(e events.Event) (events.Event, bool) {
		if !pluginTopics[e.Topic] || !receives(e.Topic) {
			return events.Event{}, false
		}
		return events.Event{Topic: e.Topic}, true
	}
}

// sync subscribes for each plugin the generation binds and ends the
// subscriptions of every plugin it no longer binds, such as one that was
// disabled, removed, replaced or refused.
func (e *pluginEvents) sync(g *toolGeneration) {
	if e == nil || e.bus == nil || e.host == nil {
		return
	}
	want := map[string]plugins.Record{}
	if g != nil && g.plugins != nil {
		for _, record := range g.plugins.Records {
			if !g.plugins.Refused(record.ID) && len(record.Subscriptions()) > 0 {
				want[record.ID+"\x00"+record.Version+"\x00"+record.Digest] = record
			}
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for key, stop := range e.subs {
		if _, ok := want[key]; !ok {
			stop()
			delete(e.subs, key)
		}
	}
	for key, record := range want {
		if e.subs[key] == nil {
			e.subs[key] = e.subscribe(record)
		}
	}
}

func (e *pluginEvents) subscribe(record plugins.Record) func() {
	done := make(chan struct{})
	filter := pluginEventFilter(record.Receiver())
	var stops []func()
	for _, pattern := range record.Subscriptions() {
		// A buffer of one coalesces: a plugin that reads slowly misses events
		// and never holds up a publisher.
		ch, stop, err := e.bus.Subscribe(events.Subscription{Pattern: pattern, Buffer: 1, Filter: filter})
		if err != nil {
			log.Printf("plugin %s %s: cannot subscribe to %s: %v", record.ID, record.Version, pattern, err)
			continue
		}
		stops = append(stops, stop)
		go e.forward(record, ch, done)
	}
	return func() {
		for _, stop := range stops {
			stop()
		}
		close(done)
	}
}

func (e *pluginEvents) forward(record plugins.Record, ch <-chan events.Event, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case <-e.host.Done():
			return
		case event := <-ch:
			ctx, cancel := context.WithTimeout(context.Background(), pluginEventDeadline)
			_ = e.host.DeliverEvent(ctx, record, event.Topic)
			cancel()
		}
	}
}
