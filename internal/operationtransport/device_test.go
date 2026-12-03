package operationtransport

import (
	"context"
	"encoding/json"
	"testing"
)

type spy struct {
	calls int
	verb  string
}

func (s *spy) PostDevice(_ context.Context, verb string, _ json.RawMessage) (json.RawMessage, error) {
	s.calls++
	s.verb = verb
	return json.RawMessage(`{}`), nil
}
func TestDeviceBindingRejectsInvalidIdentityAndTarget(t *testing.T) {
	for _, tc := range []struct {
		id      string
		version int
		verb    string
	}{
		{"", 1, "thread"}, {"bad", 1, "thread"}, {"commander.network.thread", 0, "thread"},
		{"commander.network.thread", 1, ""}, {"commander.network.thread", 1, "../thread"}, {"commander.network.thread", 1, "thread/extra"},
	} {
		b := NewDeviceBinding(tc.id, tc.version, tc.verb)
		s := new(spy)
		if b.Valid() || b.Target() != "" {
			t.Fatalf("accepted %+v", tc)
		}
		if _, err := b.Invoke(context.Background(), s, json.RawMessage(`{}`)); err == nil || s.calls != 0 {
			t.Fatalf("dispatched invalid %+v", tc)
		}
	}
}
func TestDeviceBindingTargetAndCallUseSameVerb(t *testing.T) {
	b := NewDeviceBinding("commander.network.thread", 1, "thread")
	s := new(spy)
	if b.Target() != "POST /coordinator/thread" {
		t.Fatal(b.Target())
	}
	if _, err := b.Invoke(context.Background(), s, json.RawMessage(`{}`)); err != nil || s.calls != 1 || s.verb != "thread" {
		t.Fatalf("dispatch %+v %v", s, err)
	}
}
