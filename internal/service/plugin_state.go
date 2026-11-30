package service

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"

	"agentcommander/internal/pluginstate"
)

// System plugins keep their state in sections and show it in the workspace
// feed through a projection section. Both are outside the service's run
// state: applyEndpoint's rollback after a failed persist restores s.state
// only, so a section write and a projection survive a failed core mutation.
//
// A section write is durable when it returns. A plugin whose section must
// agree with a core change writes it after that change commits, or keeps
// the section correct either way, such as by keying it to IDs the core
// change creates.

// registerStateSection registers a system plugin's state section and
// returns the handle that reads and writes it. Call it once per section at
// service construction in NewWithTools, after s.pluginState is set. The
// handle's lock is taken after s.mu, never before, so a handler holding s.mu
// may call it; an Update function must not take s.mu. A project section is
// keyed by the stable Project.ID, not the checkout path.
func (s *service) registerStateSection(plugin string, section pluginstate.Section) (*pluginstate.Handle, error) {
	return s.pluginState.Register(plugin, section)
}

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
	if s.workspace != nil && s.workspace.setPlugin(plugin, raw) {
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
