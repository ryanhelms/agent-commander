package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"agentcommander/internal/hosted"
	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// Device-class page routes serve declarative plugin pages to a remote peer
// through the device agent, which checks the peer's grant before each call:
// a current Watch grant to read, and Control as well to press. They serve
// declarative pages only: never a web panel, a native page or a plugin's own
// routes. An error says what failed in fixed words, so no local path, token
// or plugin message leaves this Mac.
const (
	// maxDevicePageBytes caps one page view sent to a peer, well inside the
	// relay's sealed result.
	maxDevicePageBytes = 128 << 10
	// deviceHoldFor is how long a peer's read keeps the page open, so the
	// plugin keeps pushing its data. Each read renews it; a peer whose
	// grant ends can no longer read, so its hold lapses.
	deviceHoldFor = 30 * time.Second
	// maxDeviceHolds caps the pages peers keep open at once.
	maxDeviceHolds = 32
)

// DevicePage is one page a peer may ask for.
type DevicePage struct {
	Plugin        string `json:"plugin"`
	PluginName    string `json:"plugin_name"`
	PluginVersion string `json:"plugin_version"`
	Page          string `json:"page"`
	Title         string `json:"title"`
}

// devicePageList is the body of GET /v1/device/plugins/pages.
type devicePageList struct {
	Pages []DevicePage `json:"pages"`
}

// deviceHolds keeps the pages peers read open for deviceHoldFor.
type deviceHolds struct {
	mu    sync.Mutex
	holds map[string]*deviceHold
}

type deviceHold struct {
	stop   func()
	timer  *time.Timer
	plugin string
}

func (p *pluginRoutes) registerDevice(mux *routeMux) {
	mux.handle("POST /v1/plugins/{id}/sharing", ownerOnly, p.reportErrors(p.setSharing))
	device := routeAuth{classes: []AuthClass{ClassDevice}}
	mux.handle("GET /v1/device/plugins/pages", device, p.reportErrors(p.devicePages))
	mux.handle("GET /v1/device/plugins/{id}/pages/{page}", device, p.reportErrors(p.devicePage))
	mux.handle("POST /v1/device/plugins/{id}/pages/{page}/commands", device, p.reportErrors(p.devicePageCommand))
}

func pageUnavailable() error { return missing("page") }

// deviceError maps a page failure to fixed words for a peer.
func deviceError(err error) error {
	switch {
	case errors.Is(err, plugins.ErrNoPage), errors.Is(err, plugins.ErrPageCapability), errors.Is(err, plugins.ErrPageNotBound):
		return pageUnavailable()
	case errors.Is(err, plugins.ErrUnknownCommand):
		return bad("the page names no such command")
	case errors.Is(err, context.DeadlineExceeded):
		return &apiError{http.StatusGatewayTimeout, "the plugin did not answer in time"}
	case errors.As(err, new(plugins.PageError)):
		return &apiError{http.StatusBadGateway, "the plugin could not answer"}
	}
	return &apiError{http.StatusBadGateway, "the plugin is unavailable"}
}

// deviceRecord finds an enabled plugin the service bound, and refuses one
// whose files no longer match their digest, in the same words as a missing
// one.
func (p *pluginRoutes) deviceRecord(id string) (plugins.Record, *plugins.Host, error) {
	host := p.binding.host
	generation, _ := p.binding.state()
	if host == nil || generation == nil || generation.plugins == nil || generation.plugins.Refused(id) {
		return plugins.Record{}, nil, pageUnavailable()
	}
	for _, record := range generation.plugins.Records {
		if record.ID == id && plugins.SharesPages(p.stateDir, record) {
			return record, host, nil
		}
	}
	p.dropDeviceHolds(id)
	return plugins.Record{}, nil, pageUnavailable()
}

// setSharing is the owner's switch for sharing one plugin's declarative
// pages with friends. The owner class refuses a bearer, a device request and
// a plugin; the hosted gateway does not forward this route, and the handler
// refuses a hosted context again in case it ever does. Turning sharing off
// ends every hold peers have on the plugin's pages.
func (p *pluginRoutes) setSharing(w http.ResponseWriter, r *http.Request) error {
	if hosted.From(r.Context()) != nil || deviceFrom(r.Context()) != "" {
		return denied()
	}
	var body struct {
		SharePages *bool `json:"share_pages"`
	}
	if err := decodePluginBody(r, &body); err != nil || body.SharePages == nil {
		return bad(`sharing needs {"share_pages": boolean}`)
	}
	p.mu.Lock()
	_, err := plugins.SetSharePages(p.stateDir, r.PathValue("id"), *body.SharePages)
	p.mu.Unlock()
	if errors.Is(err, plugins.ErrNotInstalled) {
		return missing("plugin")
	}
	if err != nil {
		return &apiError{http.StatusServiceUnavailable, "update page sharing: " + err.Error()}
	}
	if !*body.SharePages {
		p.dropDeviceHolds(r.PathValue("id"))
	}
	return p.respond(w)
}

func (p *pluginRoutes) devicePages(w http.ResponseWriter, _ *http.Request) error {
	out := devicePageList{Pages: []DevicePage{}}
	generation, _ := p.binding.state()
	if p.binding.host != nil && generation != nil && generation.plugins != nil {
		for _, record := range generation.plugins.Records {
			if generation.plugins.Refused(record.ID) || !plugins.SharesPages(p.stateDir, record) || record.Contributes == nil || record.Capabilities == nil ||
				!slices.Contains(record.Capabilities.UI, pluginapi.ManifestV2CapabilitiesUIPage) {
				continue
			}
			for _, page := range record.Contributes.Pages {
				if page.Kind == pluginapi.PageKindDeclarative {
					out.Pages = append(out.Pages, DevicePage{Plugin: record.ID, PluginName: record.Name, PluginVersion: record.Version, Page: page.ID, Title: page.Title})
				}
			}
		}
	}
	writeDeviceJSON(w, out)
	return nil
}

func (p *pluginRoutes) devicePage(w http.ResponseWriter, r *http.Request) error {
	record, host, err := p.deviceRecord(r.PathValue("id"))
	if err != nil {
		return err
	}
	page := r.PathValue("page")
	view, err := host.RenderPage(r.Context(), record, page)
	if err != nil {
		return deviceError(err)
	}
	raw, err := json.Marshal(view)
	if err != nil {
		return deviceError(err)
	}
	if len(raw) > maxDevicePageBytes {
		return &apiError{http.StatusRequestEntityTooLarge, "the page is too large to send"}
	}
	p.holdForDevice(deviceFrom(r.Context()), host, record, page)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(append(raw, '\n'))
	return nil
}

func (p *pluginRoutes) devicePageCommand(w http.ResponseWriter, r *http.Request) error {
	record, host, err := p.deviceRecord(r.PathValue("id"))
	if err != nil {
		return err
	}
	var body struct {
		Command string          `json:"command"`
		Args    json.RawMessage `json:"args"`
	}
	if err := decodePluginBody(r, &body); err != nil || body.Command == "" {
		return bad(`a command needs {"command": string, "args"?: object}`)
	}
	result, err := host.PageCommand(r.Context(), record, r.PathValue("page"), body.Command, body.Args)
	if err != nil {
		return deviceError(err)
	}
	writeDeviceJSON(w, struct {
		Result json.RawMessage `json:"result"`
	}{result})
	return nil
}

// holdForDevice opens the page for a peer, or renews the peer's hold, so
// the plugin pushes data while the peer keeps reading. It holds nothing past
// maxDeviceHolds.
func (p *pluginRoutes) holdForDevice(peer string, host *plugins.Host, record plugins.Record, page string) {
	if peer == "" {
		return
	}
	key := peer + "\x00" + record.ID + "\x00" + record.Version + "\x00" + record.Digest + "\x00" + page
	h := &p.device
	h.mu.Lock()
	defer h.mu.Unlock()
	if hold := h.holds[key]; hold != nil {
		hold.timer.Reset(deviceHoldFor)
		return
	}
	if len(h.holds) >= maxDeviceHolds {
		return
	}
	_, stop, err := host.WatchPage(record, page)
	if err != nil {
		return
	}
	if h.holds == nil {
		h.holds = map[string]*deviceHold{}
	}
	hold := &deviceHold{stop: stop, plugin: record.ID}
	hold.timer = time.AfterFunc(deviceHoldFor, func() {
		h.mu.Lock()
		if h.holds[key] == hold {
			delete(h.holds, key)
		}
		h.mu.Unlock()
		stop()
	})
	h.holds[key] = hold
}

// dropDeviceHolds ends every hold peers have on the plugin's pages.
func (p *pluginRoutes) dropDeviceHolds(id string) {
	h := &p.device
	h.mu.Lock()
	var stops []func()
	for key, hold := range h.holds {
		if hold.plugin == id && hold.timer.Stop() {
			delete(h.holds, key)
			stops = append(stops, hold.stop)
		}
	}
	h.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
}

// deviceHoldCount reports how many pages peers hold open.
func (p *pluginRoutes) deviceHoldCount() int {
	p.device.mu.Lock()
	defer p.device.mu.Unlock()
	return len(p.device.holds)
}

func writeDeviceJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
