package device

import (
	"context"

	"agentcommander.network/pilot/internal/registry"
)

// DiscoveryVersion is the contract version of the relay discovery point.
const DiscoveryVersion = 1

// A discoverySource lists relay candidates from one network. enabled, when
// set, leaves the source out of a pass for this manager's settings.
type discoverySource struct {
	enabled func(*Manager) bool
	find    func(*Manager, context.Context) ([]relayCandidate, DiscoverySource)
}

// builtinDiscovery lists the compiled-in sources. Order matters: tailnet
// candidates come first, so a checked tailnet origin wins a relay's URL.
func builtinDiscovery() []registry.Entry[discoverySource] {
	return []registry.Entry[discoverySource]{
		{Name: "tailnet", Version: DiscoveryVersion, Impl: discoverySource{find: (*Manager).tailnetCandidates}},
		{Name: "bonjour", Version: DiscoveryVersion, Impl: discoverySource{find: (*Manager).bonjourCandidates}},
		{Name: "directory", Version: DiscoveryVersion, Impl: discoverySource{
			enabled: func(m *Manager) bool { return m.cfg.DirectoryURL != "" },
			find:    (*Manager).directoryCandidates,
		}},
	}
}

func newDiscovery(entries []registry.Entry[discoverySource]) (*registry.Point[discoverySource], error) {
	for _, e := range entries {
		if e.Impl.find == nil {
			return nil, registry.ErrInvalid
		}
	}
	return registry.New("relay.discovery", DiscoveryVersion, entries...)
}
