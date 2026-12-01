package service

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
)

var projectionPluginID = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

// projectPlugin sets plugin's section of the workspace feed, the snapshot's
// "plugins" member keyed by plugin ID. A nil value removes it. The value is
// volatile: a plugin projects again from its state when the service starts.
// Every reader of the owner-only feed (/v1/ag-ui/events) sees it; the hosted
// gateway does not forward that route. The caller holds s.mu.
func (s *service) projectPlugin(plugin string, value any) error {
	if !projectionPluginID.MatchString(plugin) || len(plugin) > 64 {
		return fmt.Errorf("plugin ID %q is not a dotted lowercase name", plugin)
	}
	var raw json.RawMessage
	if value != nil {
		encoded, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("project plugin %s: %w", plugin, err)
		}
		if string(encoded) != "null" {
			raw = encoded
		}
	}
	if raw == nil {
		if _, held := s.pluginProjections[plugin]; !held {
			return nil
		}
		delete(s.pluginProjections, plugin)
	} else {
		if s.pluginProjections == nil {
			s.pluginProjections = map[string]json.RawMessage{}
		}
		s.pluginProjections[plugin] = raw
	}
	if s.workspaceSectionChanged != nil && s.workspaceSectionChanged(plugin, raw) {
		s.publish(topicWorkspaceChanged)
	}
	return nil
}

// pluginProjectionsCopy is what a new workspace projection starts from. It is
// nil until a plugin first projects, so the feed's snapshot is unchanged
// while no plugin uses it. The caller holds s.mu.
func (s *service) pluginProjectionsCopy() map[string]json.RawMessage {
	if s.pluginProjections == nil {
		return nil
	}
	return maps.Clone(s.pluginProjections)
}
