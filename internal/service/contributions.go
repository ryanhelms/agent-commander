package service

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	pluginapi "agentcommander/plugin-api"
)

// syncContributions makes the registry hold what the generation's plugins
// contribute and the extension points they declare: it puts each plugin's
// entries and points and removes every plugin that is gone. A plugin whose
// files no longer match its pinned digest contributes nothing; the Plugins
// page reports it. Removing or disabling a point's owner holds back the
// entries other plugins made to it, and the Plugins page says which plugin
// they need. Put changes nothing, and wakes no stream, when a plugin's
// entries are the same. Running owners hear of each change.
func (p *pluginRoutes) syncContributions(g *toolGeneration) {
	p.contributedMu.Lock()
	defer p.contributedMu.Unlock()
	before := p.contributions.Revision()
	present := map[string]bool{}
	if g != nil && g.plugins != nil {
		for _, record := range g.plugins.Records {
			if g.plugins.Refused(record.ID) {
				continue
			}
			owner := contributions.Owner{ID: record.ID, Version: record.Version}
			byPoint, err := record.Contributions(p.stateDir)
			if err == nil {
				_, err = p.contributions.PutRequiring(owner, byPoint, record.RequiredPlugins())
			}
			if err == nil {
				points := make([]contributions.Point, 0, len(record.ExtensionPoints))
				for _, point := range record.ExtensionPoints {
					points = append(points, contributions.Point{ID: point.ID, Version: point.Version, Schema: point.Schema})
				}
				_, err = p.contributions.Declare(owner, points)
			}
			if err != nil {
				// A plugin installed under a system plugin's ID is refused
				// and must not withdraw that system plugin's entries.
				if !p.contributions.IsSystem(record.ID) {
					p.contributions.Remove(record.ID)
				}
				log.Printf("plugin %s %s contributes nothing: %v", record.ID, record.Version, err)
				continue
			}
			present[record.ID] = true
		}
	}
	for id := range p.contributed {
		if !present[id] {
			p.contributions.Remove(id)
		}
	}
	p.contributed = present
	if after := p.contributions.Revision(); after != before && p.binding.host != nil {
		p.binding.host.NotifyExtensions(after)
	}
}

// shellOwner owns the shell's points that are not manifest keys of the kernel
// (plugin platform, item 6.13). It is no plugin and contributes nothing.
const shellOwner = "commander.shell"

// shellPoints are the window shell's remaining points, each with its contract
// schema. The service checks and publishes the entries; the app's shell reads
// them from the registry's stream. A link, a search and a readout's press all
// act only on the person's own press in the app.
var shellPoints = []struct{ id, schema string }{
	{"toolbar.readouts", "figure-entry"},
	{"search.providers", "search-provider"},
	{"onboarding.steps", "onboarding-step"},
	{"open.handlers", "open-handler"},
	{"url.handlers", "url-handler"},
}

// registerShellPoints declares the shell's points before the first plugin
// sync, so a third-party entry is published at once.
func registerShellPoints(registry *contributions.Registry) error {
	points := make([]contributions.Point, 0, len(shellPoints))
	for _, p := range shellPoints {
		schema, err := pluginapi.SchemaSource(p.schema)
		if err != nil {
			return err
		}
		points = append(points, contributions.Point{ID: p.id, Version: 1, Schema: schema})
	}
	owner := contributions.Owner{ID: shellOwner, Version: buildinfo.Current(), System: true}
	_, err := registry.Declare(owner, points)
	return err
}

func (p *pluginRoutes) listContributions(w http.ResponseWriter, _ *http.Request) error {
	writeHarnessJSON(w, p.contributions.Snapshot())
	return nil
}

// streamContributions sends the registry snapshot on connection and again
// after each change. A reader that falls behind or reconnects receives the
// current snapshot, so it never has to replay missed changes.
func (p *pluginRoutes) streamContributions(w http.ResponseWriter, r *http.Request) error {
	wake, cancel := p.contributions.Subscribe()
	defer cancel()
	control := http.NewResponseController(w)
	write := func(frame []byte) error {
		_ = control.SetWriteDeadline(time.Now().Add(8 * time.Second))
		if _, err := w.Write(frame); err != nil {
			return err
		}
		return control.Flush()
	}
	sent := -1
	send := func() error {
		snapshot := p.contributions.Snapshot()
		if snapshot.Revision == sent {
			return nil
		}
		frame, err := json.Marshal(snapshot)
		if err != nil {
			return err
		}
		sent = snapshot.Revision
		return write(append(append([]byte("data: "), frame...), '\n', '\n'))
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	if err := send(); err != nil {
		return nil
	}
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-wake:
			if send() != nil {
				return nil
			}
		case <-heartbeat.C:
			if write([]byte(": heartbeat\n\n")) != nil {
				return nil
			}
		}
	}
}
