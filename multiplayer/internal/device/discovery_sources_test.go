package device

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"agentcommander.network/pilot/internal/devicekeys"
	"agentcommander.network/pilot/internal/registry"
)

func discoveryTestConfig(t *testing.T) ManagerConfig {
	base := t.TempDir()
	missing := filepath.Join(base, "missing")
	return ManagerConfig{
		Dir: filepath.Join(base, "state"), CommanderSocket: filepath.Join(base, "commander.sock"),
		Secrets: func(relay string) (devicekeys.Store, error) {
			return devicekeys.Directory(filepath.Join(base, "secrets", key(relay)))
		},
		OpenBrowser: func(string) error { return nil }, NoPresence: true, Tailscale: missing, DNSSD: missing,
	}
}

func TestBuiltinDiscoveryKeepsSourceOrder(t *testing.T) {
	m, err := NewManager(context.Background(), discoveryTestConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if got := m.discovery.Names(); !slices.Equal(got, []string{"tailnet", "bonjour", "directory"}) {
		t.Fatalf("discovery sources = %v", got)
	}
}

func TestDeviceStartupRejectsDuplicateAndIncompatibleDiscovery(t *testing.T) {
	duplicate := append(builtinDiscovery(), builtinDiscovery()[1])
	incompatible := builtinDiscovery()
	incompatible[2].Version = DiscoveryVersion + 1
	for _, tc := range []struct {
		name    string
		sources []registry.Entry[discoverySource]
		want    error
	}{
		{"duplicate name", duplicate, registry.ErrDuplicate},
		{"incompatible version", incompatible, registry.ErrIncompatible},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := discoveryTestConfig(t)
			cfg.discovery = tc.sources
			m, err := NewManager(context.Background(), cfg)
			if m != nil {
				m.Close()
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("NewManager = %v, want %v", err, tc.want)
			}
		})
	}
}
