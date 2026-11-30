package plugins

import (
	"fmt"

	pluginapi "agentcommander/plugin-api"
)

// PackPoint is the extension point the Teams system plugin declares for
// prompts, skills, instructions and run templates (plugin platform, item
// 6.14).
const PackPoint = "agent.packs"

// AgentPacks reads the snapshot's agent.packs: entries whose ID the owner
// may use, whose item IDs are unique within the pack, and that no other
// plugin also contributes. A pack is listed only. Nothing here reads a
// pack's files or offers them to a run: anything an agent can reach needs a
// per-project grant, and packs have none yet.
func AgentPacks(snapshot pluginapi.ContributionSnapshot) ([]Integration[pluginapi.AgentPack], map[string][]string) {
	return integrationEntries(snapshot, PackPoint, func(e pluginapi.AgentPack) string { return e.ID },
		func(_ pluginapi.Contribution, e pluginapi.AgentPack) error {
			seen := map[string]bool{}
			for _, item := range e.Items {
				if seen[item.ID] {
					return fmt.Errorf("pack %q repeats item %q", e.ID, item.ID)
				}
				seen[item.ID] = true
			}
			return nil
		})
}
