package service

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"agentcommander/internal/contributions"
)

// syncContributions makes the registry hold what the generation's plugins
// contribute: it puts each plugin's entries and removes every plugin that is
// gone. A plugin whose files no longer match its pinned digest contributes
// nothing; the Plugins page reports it. Put changes nothing, and wakes no
// stream, when a plugin's entries are the same.
func (p *pluginRoutes) syncContributions(g *toolGeneration) {
	p.contributedMu.Lock()
	defer p.contributedMu.Unlock()
	present := map[string]bool{}
	if g != nil && g.plugins != nil {
		for _, record := range g.plugins.Records {
			if g.plugins.Refused(record.ID) {
				continue
			}
			byPoint, err := record.Contributions(p.stateDir)
			if err == nil {
				_, err = p.contributions.Put(contributions.Owner{ID: record.ID, Version: record.Version}, byPoint)
			}
			if err != nil {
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
