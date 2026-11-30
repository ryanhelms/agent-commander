package identity

import (
	"context"

	"agentcommander.network/pilot/internal/registry"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ProviderVersion is the contract version of the identity point.
const ProviderVersion = 1

// DefaultProvider names the OpenID Connect provider, the only built-in. It
// accepts any configured issuer and handles Google's claim quirks.
const DefaultProvider = "oidc"

// Provider starts device enrollment and authentication for one relay.
type Provider func(ctx context.Context, pool *pgxpool.Pool, cfg Config) (*Server, error)

// Providers lists the built-in identity providers.
func Providers() []registry.Entry[Provider] {
	return []registry.Entry[Provider]{{Name: DefaultProvider, Version: ProviderVersion, Impl: New}}
}
