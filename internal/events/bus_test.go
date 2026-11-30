package events

import (
	"encoding/json"
	"testing"
	"time"
)

func subscribe(t *testing.T, b *Bus, s Subscription) <-chan Event {
	t.Helper()
	ch, cancel, err := b.Subscribe(s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)
	return ch
}

func drain(ch <-chan Event) []string {
	var topics []string
	for {
		select {
		case e := <-ch:
			topics = append(topics, e.Topic)
		default:
			return topics
		}
	}
}

func publish(t *testing.T, b *Bus, e Event) {
	t.Helper()
	if err := b.Publish(e); err != nil {
		t.Fatal(err)
	}
}

func TestSubscriberReceivesOnlyItsTopic(t *testing.T) {
	b := New()
	workspace := subscribe(t, b, Subscription{Pattern: "workspace.changed", Buffer: 8})
	runs := subscribe(t, b, Subscription{Pattern: "run.*", Buffer: 8})
	for _, topic := range []string{"workspace.changed", "run.closed", "run", "runner.closed", "run.worker.added", "workspace.changed.more"} {
		publish(t, b, Event{Topic: topic})
	}
	if got := drain(workspace); len(got) != 1 || got[0] != "workspace.changed" {
		t.Fatalf("exact subscriber got %q", got)
	}
	got := drain(runs)
	if len(got) != 2 || got[0] != "run.closed" || got[1] != "run.worker.added" {
		t.Fatalf("prefix subscriber got %q", got)
	}
}

func TestFilterSelectsAndRedactsPerSubscriber(t *testing.T) {
	b := New()
	type payload struct {
		Worker string `json:"worker"`
		Path   string `json:"path,omitempty"`
	}
	full := subscribe(t, b, Subscription{Pattern: "run.*", Buffer: 4})
	redacted := subscribe(t, b, Subscription{Pattern: "run.*", Buffer: 4, Filter: func(e Event) (Event, bool) {
		var p payload
		if json.Unmarshal(e.Payload, &p) != nil || p.Worker != "w1" {
			return e, false
		}
		e.Payload[0] = 'X' // A careless filter must not corrupt other subscribers' bytes.
		e.Payload, _ = json.Marshal(payload{Worker: p.Worker})
		return e, true
	}})
	original := []byte(`{"worker":"w1","path":"/private"}`)
	publish(t, b, Event{Topic: "run.closed", Payload: original})
	publish(t, b, Event{Topic: "run.closed", Payload: []byte(`{"worker":"w2"}`)})

	if e := <-full; string(e.Payload) != `{"worker":"w1","path":"/private"}` {
		t.Fatalf("unfiltered subscriber got %s", e.Payload)
	}
	if e := <-full; string(e.Payload) != `{"worker":"w2"}` {
		t.Fatalf("unfiltered subscriber got %s", e.Payload)
	}
	if e := <-redacted; string(e.Payload) != `{"worker":"w1"}` {
		t.Fatalf("redacted subscriber got %s", e.Payload)
	}
	if extra := drain(redacted); len(extra) != 0 {
		t.Fatalf("filter let through %q", extra)
	}
	if string(original) != `{"worker":"w1","path":"/private"}` {
		t.Fatalf("publisher's payload changed to %s", original)
	}
}

func TestFullSubscriberNeverBlocksPublisher(t *testing.T) {
	b := New()
	stalled := subscribe(t, b, Subscription{Pattern: "workspace.changed"})
	live := subscribe(t, b, Subscription{Pattern: "workspace.changed", Buffer: 100})
	done := make(chan struct{})
	go func() {
		for range 100 {
			_ = b.Publish(Event{Topic: "workspace.changed"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("publish blocked on a full subscriber")
	}
	if n := len(drain(stalled)); n != 1 {
		t.Fatalf("one-slot subscriber held %d wakes, want 1", n)
	}
	if n := len(drain(live)); n != 100 {
		t.Fatalf("buffered subscriber got %d events, want 100", n)
	}
}

func TestCancelEndsDelivery(t *testing.T) {
	b := New()
	ch, cancel, err := b.Subscribe(Subscription{Pattern: "workspace.changed"})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	cancel()
	publish(t, b, Event{Topic: "workspace.changed"})
	if got := drain(ch); len(got) != 0 {
		t.Fatalf("cancelled subscriber got %q", got)
	}
}

func TestMalformedTopicsAreRefused(t *testing.T) {
	b := New()
	for _, pattern := range []string{"", "*", "Run.x", "a.*.b", "run.", "run*", ".run"} {
		if _, _, err := b.Subscribe(Subscription{Pattern: pattern}); err == nil {
			t.Errorf("pattern %q was accepted", pattern)
		}
	}
	for _, topic := range []string{"", "run.*", "Run", "run."} {
		if err := b.Publish(Event{Topic: topic}); err == nil {
			t.Errorf("topic %q was accepted", topic)
		}
	}
}
