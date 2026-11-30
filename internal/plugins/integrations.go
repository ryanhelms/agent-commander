package plugins

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	pluginapi "agentcommander/plugin-api"
)

// The extension points the Agents system plugin declares for an issue
// tracker and a version control system (plugin platform, item 6.14).
const (
	TaskPoint = "integrations.tasks"
	VCSPoint  = "integrations.vcs"
)

// Integration is one published entry of an integration point, with the
// plugin that owns it.
type Integration[T any] struct {
	Owner, OwnerVersion string
	System              bool
	Entry               T
}

// CheckIntegrationID refuses an entry ID outside the owner's namespace: the
// ID is the plugin's ID or starts with it and a dot. The point's schema
// cannot see the owner, so every reader of the point applies this rule, for
// system plugins too.
func CheckIntegrationID(owner, id string) error {
	if !pluginID.MatchString(id) || len(id) > 64 || (id != owner && !strings.HasPrefix(id, owner+".")) {
		return fmt.Errorf("id %q must be the plugin id %q or start with it and a dot", id, owner)
	}
	return nil
}

// TaskIntegrations reads the snapshot's integrations.tasks. A third-party
// entry is kept only when its read_issue tool is a published read tool of
// the same plugin, so an entry can never route an agent to Commander's own
// tools or another plugin's, or to their credentials. A system entry names a
// compiled tool, which is not in the snapshot. Problems lists the rest by
// owner.
func TaskIntegrations(snapshot pluginapi.ContributionSnapshot) ([]Integration[pluginapi.TaskIntegration], map[string][]string) {
	readTools := map[string]string{}
	for _, c := range snapshot.Contributions {
		if c.Point != "tools" || c.System {
			continue
		}
		var tool pluginapi.Tool
		if json.Unmarshal(c.Value, &tool) == nil && tool.Action == pluginapi.ToolActionRead {
			readTools[tool.ID] = c.Owner
		}
	}
	return integrationEntries(snapshot, TaskPoint, func(e pluginapi.TaskIntegration) string { return e.ID }, func(c pluginapi.Contribution, e pluginapi.TaskIntegration) error {
		if !c.System && readTools[e.Tools.ReadIssue] != c.Owner {
			return fmt.Errorf("read_issue %q is not a read tool of plugin %s", e.Tools.ReadIssue, c.Owner)
		}
		return nil
	})
}

// VCSIntegrations reads the snapshot's integrations.vcs. Entries are listed
// only: run worktrees, commits and integration use Git directly.
func VCSIntegrations(snapshot pluginapi.ContributionSnapshot) ([]Integration[pluginapi.VCSIntegration], map[string][]string) {
	return integrationEntries(snapshot, VCSPoint, func(e pluginapi.VCSIntegration) string { return e.ID },
		func(pluginapi.Contribution, pluginapi.VCSIntegration) error { return nil })
}

// integrationEntries reads one point's entries whose ID the owner may use,
// that pass check and that no other plugin also contributes. The registry
// has already checked each entry against the point's schema.
func integrationEntries[T any](snapshot pluginapi.ContributionSnapshot, point string,
	idOf func(T) string, check func(pluginapi.Contribution, T) error) ([]Integration[T], map[string][]string) {
	problems := map[string][]string{}
	owners := map[string][]string{}
	var candidates []Integration[T]
	for _, c := range snapshot.Contributions {
		if c.Point != point {
			continue
		}
		var entry T
		err := json.Unmarshal(c.Value, &entry)
		if err == nil {
			err = CheckIntegrationID(c.Owner, idOf(entry))
		}
		if err == nil {
			err = check(c, entry)
		}
		if err != nil {
			problems[c.Owner] = append(problems[c.Owner], fmt.Sprintf("%s entry: %v", point, err))
			continue
		}
		if !slices.Contains(owners[idOf(entry)], c.Owner) {
			owners[idOf(entry)] = append(owners[idOf(entry)], c.Owner)
		}
		candidates = append(candidates, Integration[T]{Owner: c.Owner, OwnerVersion: c.OwnerVersion, System: c.System, Entry: entry})
	}
	var entries []Integration[T]
	seen := map[string]bool{}
	for _, c := range candidates {
		id := idOf(c.Entry)
		switch {
		case len(owners[id]) > 1:
			problems[c.Owner] = append(problems[c.Owner], fmt.Sprintf("%s entry: id %q is contributed by more than one plugin (%s)",
				point, id, strings.Join(slices.Sorted(slices.Values(owners[id])), ", ")))
		case seen[id]:
			problems[c.Owner] = append(problems[c.Owner], fmt.Sprintf("%s entry: id %q is repeated", point, id))
		default:
			seen[id] = true
			entries = append(entries, c)
		}
	}
	for owner, list := range problems {
		problems[owner] = slices.Compact(list)
	}
	return entries, problems
}
