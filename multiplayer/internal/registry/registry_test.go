package registry

import (
	"errors"
	"slices"
	"testing"
)

func TestPointKeepsOrderAndLooksUpByName(t *testing.T) {
	p, err := New("relay.discovery", 1, Entry[int]{"tailnet", 1, 1}, Entry[int]{"bonjour", 1, 2}, Entry[int]{"directory", 1, 3})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Names(); !slices.Equal(got, []string{"tailnet", "bonjour", "directory"}) {
		t.Fatalf("names = %v", got)
	}
	if v, err := p.Lookup("bonjour"); err != nil || v != 2 {
		t.Fatalf("lookup = %d, %v", v, err)
	}
	if _, err := p.Lookup("mdns"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("unknown lookup = %v", err)
	}
	if p.Name() != "relay.discovery" || p.Version() != 1 {
		t.Fatalf("point = %s v%d", p.Name(), p.Version())
	}
}

func TestPointRefusesDuplicateIncompatibleAndInvalid(t *testing.T) {
	for _, tc := range []struct {
		name    string
		point   string
		version int
		entries []Entry[int]
		want    error
	}{
		{"duplicate name", "relay.delivery", 1, []Entry[int]{{"jetstream", 1, 1}, {"jetstream", 1, 2}}, ErrDuplicate},
		{"newer major", "relay.delivery", 1, []Entry[int]{{"jetstream", 2, 1}}, ErrIncompatible},
		{"older major", "relay.delivery", 2, []Entry[int]{{"jetstream", 1, 1}}, ErrIncompatible},
		{"empty name", "relay.delivery", 1, []Entry[int]{{"", 1, 1}}, ErrInvalid},
		{"upper-case name", "relay.delivery", 1, []Entry[int]{{"JetStream", 1, 1}}, ErrInvalid},
		{"bad point", "Relay", 1, nil, ErrInvalid},
		{"zero version", "relay.delivery", 0, nil, ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.point, tc.version, tc.entries...); !errors.Is(err, tc.want) {
				t.Fatalf("New = %v, want %v", err, tc.want)
			}
		})
	}
}
