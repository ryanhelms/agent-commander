package main

import (
	"context"
	"crypto/tls"
	"errors"
	"testing"

	"agentcommander.network/pilot/internal/registry"
)

func TestBuiltinRelayRegistriesStart(t *testing.T) {
	c, err := chooseRelay(builtinRelayEntries())
	if err != nil {
		t.Fatal(err)
	}
	if c.selection == nil || c.transport == nil || c.delivery == nil || c.identity == nil {
		t.Fatalf("missing implementation: %+v", c)
	}
}

// serveRelay checks the registries before it touches the database, broker or
// listener, so a nil pool and connection never get used here.
func TestRelayStartupRejectsDuplicateAndIncompatibleImplementations(t *testing.T) {
	duplicate := builtinRelayEntries()
	duplicate.delivery = append(duplicate.delivery, duplicate.delivery[0])
	incompatible := builtinRelayEntries()
	incompatible.identity[0].Version = 2
	missing := builtinRelayEntries()
	missing.transport = nil
	for _, tc := range []struct {
		name    string
		entries relayEntries
		want    error
	}{
		{"duplicate name", duplicate, registry.ErrDuplicate},
		{"incompatible version", incompatible, registry.ErrIncompatible},
		{"no default", missing, registry.ErrUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := serveRelay(context.Background(), nil, tls.Certificate{}, nil, nil, relaySettings{edge: "edge-a", entries: &tc.entries})
			if !errors.Is(err, tc.want) {
				t.Fatalf("serveRelay = %v, want %v", err, tc.want)
			}
		})
	}
}
