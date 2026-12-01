package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"reflect"
	"time"

	"agentcommander/internal/events"
	"agentcommander/internal/notices"
	"agentcommander/internal/plugins"
)

// topicNoticesChanged wakes the notice stream after an in-process change. A
// change made by another process, such as agentctl, is found by the poll.
const topicNoticesChanged = "notices.changed"

// noticeRoutes serve the notice bus: the whole current set, once or as a
// stream. Reading notices reads local state only and never runs gh.
type noticeRoutes struct {
	stateDir string
	bus      *events.Bus
	sources  notices.Reader
}

func (n *noticeRoutes) register(mux *routeMux) {
	mux.handle("GET /v1/notices", ownerOnly, n.list)
	mux.handle("GET /v1/notices/events", ownerOnly, n.stream)
}

func (n *noticeRoutes) list(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, n.sources.Read(n.stateDir))
}

// stream sends the whole set on connection and again whenever it changes. It
// reads again on a bus wake, when a watched file's stamp changes (checked
// every second), and on the ten second heartbeat, which covers filesystems
// with coarse modification times.
func (n *noticeRoutes) stream(w http.ResponseWriter, r *http.Request) {
	wake, unsubscribe, err := n.bus.Subscribe(events.Subscription{Pattern: topicNoticesChanged})
	if err != nil {
		respondError(w, &apiError{http.StatusServiceUnavailable, "notices are unavailable"})
		return
	}
	defer unsubscribe()
	control := http.NewResponseController(w)
	write := func(frame []byte) error {
		_ = control.SetWriteDeadline(time.Now().Add(8 * time.Second))
		if _, err := w.Write(frame); err != nil {
			return err
		}
		return control.Flush()
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	var sent *notices.Set
	stamp := ""
	refresh := func(force bool) error {
		now := n.sources.Stamp(n.stateDir)
		if !force && sent != nil && now == stamp {
			return nil
		}
		stamp = now
		set := n.sources.Read(n.stateDir)
		if sent != nil && reflect.DeepEqual(*sent, set) {
			return nil
		}
		frame, err := json.Marshal(set)
		if err != nil {
			return err
		}
		sent = &set
		return write(append(append([]byte("data: "), frame...), '\n', '\n'))
	}
	if refresh(true) != nil {
		return
	}
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-wake:
			if refresh(true) != nil {
				return
			}
		case <-poll.C:
			if refresh(false) != nil {
				return
			}
		case <-heartbeat.C:
			if refresh(true) != nil || write([]byte(": heartbeat\n\n")) != nil {
				return
			}
		}
	}
}

// registerUpdates adds the plugin update check routes. Only POST
// /v1/plugins/updates/check runs gh; the person or the Updates page asks
// for it. Nothing checks on a timer, at service start or when a stream
// connects.
func (p *pluginRoutes) registerUpdates(mux *routeMux) {
	mux.handle("GET /v1/plugins/updates", ownerOnly, p.reportErrors(p.listUpdates))
	mux.handle("POST /v1/plugins/updates/check", ownerOnly, p.reportErrors(p.checkUpdates))
}

// UpdateList is the body of GET /v1/plugins/updates and of POST
// /v1/plugins/updates/check.
type UpdateList struct {
	Updates []plugins.UpdateCheck `json:"updates"`
}

func (p *pluginRoutes) listUpdates(w http.ResponseWriter, _ *http.Request) error {
	updates, err := plugins.Updates(p.stateDir)
	if err != nil {
		return &apiError{http.StatusServiceUnavailable, "read update checks: " + err.Error()}
	}
	writeJSON(w, UpdateList{Updates: updates})
	return nil
}

// checkUpdates reads the newest release of every plugin installed from a
// release, or of {"id": ...}. It stages and installs nothing, and it does
// not hold the grant lock while gh runs.
func (p *pluginRoutes) checkUpdates(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		ID string `json:"id"`
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		return bad("invalid request body: " + err.Error())
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&body); err != nil {
			return bad(`invalid request body: ` + err.Error() + `; send nothing, or {"id": string}`)
		}
	}
	checked, err := plugins.CheckUpdates(r.Context(), p.stateDir, body.ID, p.github)
	p.noticesChanged()
	if errors.Is(err, plugins.ErrNotInstalled) {
		return missing("plugin")
	}
	if err != nil {
		return bad(err.Error())
	}
	writeJSON(w, UpdateList{Updates: checked})
	return nil
}

// noticesChanged wakes open notice streams.
func (p *pluginRoutes) noticesChanged() {
	if p.bus == nil {
		return
	}
	if err := p.bus.Publish(events.Event{Topic: topicNoticesChanged}); err != nil {
		log.Printf("cannot publish %s: %v", topicNoticesChanged, err)
	}
}
