// Package repositories defines the service-side repository identity adapter.
// Resolving an identity never grants access or validates a local checkout.
package repositories

import "context"

// Identity distinguishes an immutable provider repository from its name and
// from each project-specific attachment or local checkout.
type Identity struct {
	ContractVersion int    `json:"contract_version"`
	ProviderID      string `json:"provider_id"`
	InstanceID      string `json:"instance_id"`
	RepositoryID    string `json:"repository_id"`
}

type Resolution struct {
	ContractVersion  int      `json:"contract_version"`
	Identity         Identity `json:"identity"`
	CanonicalLocator string   `json:"canonical_locator"`
}

// Resolver is implemented by a selected provider instance. The service must
// independently authenticate the caller, select the instance and recheck
// authorization, origin and current policy before persisting an attachment.
type Resolver interface {
	Resolve(ctx context.Context, instanceID, origin string) (Resolution, error)
}
