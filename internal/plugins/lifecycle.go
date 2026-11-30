package plugins

import (
	"errors"
	"fmt"
	"slices"
)

// State is where an installed plugin is in its lifecycle, as the Plugins page
// shows it. The service derives it from the record, the bound generation and
// the host; only Disabled is stored.
//
// The plan's other states do not occur as separate states yet. Installing is
// the consent, so an installed plugin is always consented and starts enabled.
// A removed plugin is no longer listed.
type State string

const (
	// StateEnabled binds the plugin's tools and contributions; no process runs.
	StateEnabled State = "enabled"
	// StateRunning is enabled with a live plugin process.
	StateRunning State = "running"
	// StateDegraded is enabled, but the service refuses the plugin or some of
	// its contributions.
	StateDegraded State = "degraded"
	// StateDisabled binds nothing, runs nothing and keeps the plugin's data.
	StateDisabled State = "disabled"
)

// StateOf returns the state of an installed record. problem is why the service
// refuses the plugin or its contributions, and running reports a live process.
func StateOf(record Record, problem string, running bool) State {
	switch {
	case record.Disabled:
		return StateDisabled
	case problem != "":
		return StateDegraded
	case running:
		return StateRunning
	default:
		return StateEnabled
	}
}

// ErrNotInstalled reports an enable or disable of a plugin that is not installed.
var ErrNotInstalled = errors.New("plugin is not installed")

// SetEnabled enables or disables an installed plugin. It changes only
// installed.json: the plugin's files, data, log and grants stay. A running
// service withdraws or restores the plugin when it next reads the file. It
// writes nothing when the plugin is already in the requested state.
func SetEnabled(stateDir, id string, enabled bool) (Record, error) {
	installed, err := List(stateDir)
	if err != nil {
		return Record{}, err
	}
	index := slices.IndexFunc(installed, func(r Record) bool { return r.ID == id })
	if index < 0 {
		return Record{}, fmt.Errorf("%w: %s", ErrNotInstalled, id)
	}
	if installed[index].Disabled == !enabled {
		return installed[index], nil
	}
	installed[index].Disabled = !enabled
	if err := saveInstalled(stateDir, installed); err != nil {
		return Record{}, err
	}
	return installed[index], nil
}
