package service

import (
	"fmt"
	"log"
	"net/http"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/harness"
	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// harnessesPluginID is the Harnesses system plugin, the same ID as its Swift
// half (HarnessesSystemPlugin).
const harnessesPluginID = "commander.harnesses"

// registerHarnessesPlugin declares the harnesses.entries point. Call it
// before the first plugin sync, so a third-party entry is published at once
// and never waits. The plugin's routes register on the service's route mux
// (harnessRoutes.register), because the kernel's routes point places a
// plugin's routes under /v1/plugins/{id}; its stream and settings are the
// harness monitor's.
func registerHarnessesPlugin(registry *contributions.Registry) error {
	schema, err := pluginapi.SchemaSource("harness-entry")
	if err != nil {
		return err
	}
	owner := contributions.Owner{ID: harnessesPluginID, Version: buildinfo.Current(), System: true}
	_, err = registry.Declare(owner, []contributions.Point{{ID: plugins.HarnessPoint, Version: 1, Schema: schema}})
	return err
}

// followContributions keeps the monitor's contributed harnesses equal to
// the registry's harnesses.entries until the process ends.
func (h *harnessRoutes) followContributions(m *harness.Monitor) {
	if h.contributions == nil {
		return
	}
	wake, _ := h.contributions.Subscribe()
	m.SetContributed(contributedHarnesses(h.stateDir, h.contributions.Snapshot()))
	go func() {
		for range wake {
			m.SetContributed(contributedHarnesses(h.stateDir, h.contributions.Snapshot()))
		}
	}()
}

func harnessContributionProblems(snapshot pluginapi.ContributionSnapshot) map[string][]string {
	_, problems := plugins.HarnessEntries(snapshot)
	return problems
}

// contributedHarnesses turns the published third-party harness entries into
// monitor entries. The registry publishes only enabled plugins whose files
// match their pinned digest, and entries that match the point's schema;
// plugins.HarnessEntries also leaves out an ID outside its owner's namespace
// or one two plugins contribute.
func contributedHarnesses(stateDir string, snapshot pluginapi.ContributionSnapshot) []harness.Entry {
	entries, problems := plugins.HarnessEntries(snapshot)
	for owner, list := range problems {
		for _, problem := range list {
			log.Printf("plugin %s: %s", owner, problem)
		}
	}
	out := make([]harness.Entry, 0, len(entries))
	for _, c := range entries {
		e := c.Entry
		adapter, err := plugins.Harness{Entry: e, Plugin: plugins.Record{ID: c.Owner, Version: c.OwnerVersion}}.AdapterPath(stateDir)
		if err != nil {
			adapter = ""
		}
		kind, group := string(e.Kind), string(e.Group)
		if kind == "" {
			kind = "agent"
		}
		if group == "" {
			group = "open_source"
		}
		out = append(out, harness.Entry{
			ID: e.ID, Name: e.Name, Vendor: e.Vendor, Kind: kind, Group: group, Website: e.Website,
			Managed: true, Binaries: e.Binaries, Models: e.Models,
			Contribution: &harness.Contribution{
				Plugin: c.Owner, PluginVersion: c.OwnerVersion, Accent: e.Accent,
				Adapter: adapter, AdapterName: e.Acp.Command,
			},
		})
	}
	return out
}

// registerHarnessRoutes adds the Harnesses system plugin's routes to the
// service mux: the catalog notice stream and the harness monitor's routes,
// which read third-party harnesses.entries from registry.
func (s *service) registerHarnessRoutes(mux *routeMux, stateDir string, launcher Launcher, registry *contributions.Registry) {
	mux.handle("GET /v1/catalog/notices/events", ownerOnly, s.streamCatalogNotices)
	h := &harnessRoutes{stateDir: stateDir, launcher: launcher, contributions: registry}
	s.agentsState().prepareHarnessGate = h.prepareLaunchGate
	h.register(mux)
	s.observeWorkerCredentials(h, launcher)
}

// Load settings during launch preparation, outside the service mutex. The
// returned gate only reads memory so admission can recheck after preparation.
func (h *harnessRoutes) prepareLaunchGate(id string) func() (string, error) {
	monitor, err := h.get()
	return func() (string, error) {
		if err != nil {
			return "", &apiError{http.StatusServiceUnavailable, "harness launch settings are unavailable"}
		}
		settings := monitor.LaunchSettings(id)
		if !settings.Enabled {
			return "", conflict(fmt.Sprintf("harness %q is disabled for new runs", id))
		}
		if id == "claude" || id == "codex" {
			return settings.DefaultModel, nil
		}
		return "", nil
	}
}
