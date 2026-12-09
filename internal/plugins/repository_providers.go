package plugins

import (
	"encoding/json"
	"fmt"

	pluginapi "agentcommander/plugin-api"
)

// RepositoryProviderPoint describes providers available for discovery. A
// contribution does not register an operation or grant access.
const RepositoryProviderPoint = "repositories.providers"

// RepositoryProvider is a declarative provider contribution. The registry
// validates entries against the repository-provider schema before publication.
type RepositoryProvider struct {
	ContractVersion int                      `json:"contract_version"`
	ID              string                   `json:"id"`
	Name            string                   `json:"name"`
	Capabilities    []string                 `json:"capabilities"`
	Tools           *RepositoryProviderTools `json:"tools,omitempty"`
}

type RepositoryProviderTools struct {
	ResolveIdentity RepositoryProviderTool `json:"resolve_identity"`
}

type RepositoryProviderTool struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

// RepositoryProviders returns schema-valid declarations whose IDs belong to
// their contributing plugin. If a resolver is named, it must be a published
// read tool at that exact version, owned by the same plugin version and
// system identity. An entry without tools remains discoverable. Even a
// matching declaration is not an executable or authorized binding: the host
// must additionally pin its package digest, select an instance and credential,
// and check current authority before invoking it.
func RepositoryProviders(snapshot pluginapi.ContributionSnapshot) ([]Integration[RepositoryProvider], map[string][]string) {
	type toolKey struct {
		owner, id string
		version   int
	}
	type toolStatus struct {
		count        int
		read         bool
		ownerVersion string
		system       bool
	}
	tools := map[toolKey]toolStatus{}
	for _, contribution := range snapshot.Contributions {
		if contribution.Point != "tools" {
			continue
		}
		var tool pluginapi.Tool
		if json.Unmarshal(contribution.Value, &tool) == nil && CheckIntegrationID(contribution.Owner, tool.ID) == nil {
			key := toolKey{owner: contribution.Owner, id: tool.ID, version: tool.Version}
			status := tools[key]
			status.count++
			status.read = tool.Action == pluginapi.ToolActionRead
			status.ownerVersion = contribution.OwnerVersion
			status.system = contribution.System
			tools[key] = status
		}
	}
	return integrationEntries(snapshot, RepositoryProviderPoint, func(entry RepositoryProvider) string { return entry.ID },
		func(contribution pluginapi.Contribution, entry RepositoryProvider) error {
			if entry.Tools == nil {
				return nil
			}
			tool := entry.Tools.ResolveIdentity
			key := toolKey{owner: contribution.Owner, id: tool.ID, version: tool.Version}
			if status := tools[key]; status.count != 1 || !status.read || status.ownerVersion != contribution.OwnerVersion || status.system != contribution.System {
				return fmt.Errorf("resolve_identity %q version %d is not a unique read tool of plugin %s at the same owner version and system identity", tool.ID, tool.Version, contribution.Owner)
			}
			return nil
		})
}
