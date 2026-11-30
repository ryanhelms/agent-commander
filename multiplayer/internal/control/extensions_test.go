package control

import (
	"encoding/json"
	"testing"
	"time"
)

func TestAddressedSelectionRefusesRepeatedChildren(t *testing.T) {
	child := func(id, resource, action string) Addressed {
		return Addressed{ID: id, Device: "d1", Resource: resource, Action: action, Envelope: json.RawMessage(`"a..c.d.e"`)}
	}
	if err := addressedSelection([]Addressed{child("c1", "r1", "agent.ask"), child("c2", "r2", "agent.ask")}); err != nil {
		t.Fatalf("distinct children refused: %v", err)
	}
	for name, children := range map[string][]Addressed{
		"same ID":              {child("c1", "r1", "agent.ask"), child("c1", "r2", "agent.ask")},
		"same resource action": {child("c1", "r1", "agent.ask"), child("c2", "r1", "agent.ask")},
		"unsealed":             {{ID: "c1", Device: "d1", Resource: "r1", Action: "agent.ask", Envelope: json.RawMessage(`"plain"`)}},
	} {
		if err := addressedSelection(children); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestLongPollWakesOnlyTheWatchedDevice(t *testing.T) {
	tr := newLongPoll()
	a, doneA := tr.Watch("a")
	defer doneA()
	b, doneB := tr.Watch("b")
	defer doneB()
	tr.Wake("a")
	select {
	case <-a:
	case <-time.After(time.Second):
		t.Fatal("device a was not woken")
	}
	select {
	case <-b:
		t.Fatal("device b was woken")
	default:
	}
}
