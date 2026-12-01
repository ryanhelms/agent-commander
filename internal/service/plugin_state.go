package service

import "agentcommander/internal/pluginstate"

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
