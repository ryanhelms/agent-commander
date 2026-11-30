package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"agentcommander/internal/plugins"
)

// registerPages adds the owner's routes for declarative plugin pages: read
// a page, follow its data, and send a press back to the plugin. The plugin
// itself never calls these; it reaches the host only over its MCP pipe, as
// its plugins.Principal.
func (p *pluginRoutes) registerPages(mux *routeMux) {
	mux.handle("GET /v1/plugins/{id}/pages/{page}", ownerOnly, p.reportErrors(p.page))
	mux.handle("GET /v1/plugins/{id}/pages/{page}/events", ownerOnly, p.reportErrors(p.streamPage))
	mux.handle("POST /v1/plugins/{id}/pages/{page}/commands", ownerOnly, p.reportErrors(p.pageCommand))
}

// boundPage finds the enabled plugin the service bound, and refuses one
// whose files no longer match their digest.
func (p *pluginRoutes) boundPage(r *http.Request) (plugins.Record, *plugins.Host, error) {
	host := p.binding.host
	if host == nil {
		return plugins.Record{}, nil, &apiError{http.StatusServiceUnavailable, "this service has no plugin host"}
	}
	generation, _ := p.binding.state()
	id := r.PathValue("id")
	if generation == nil || generation.plugins == nil {
		return plugins.Record{}, nil, missing("plugin")
	}
	if generation.plugins.Refused(id) {
		return plugins.Record{}, nil, conflict("plugin " + id + " is refused; see the Plugins page")
	}
	for _, record := range generation.plugins.Records {
		if record.ID == id {
			return record, host, nil
		}
	}
	return plugins.Record{}, nil, missing("plugin")
}

func pageError(err error) error {
	var plugin plugins.PageError
	switch {
	case errors.Is(err, plugins.ErrNoPage):
		return missing("page")
	case errors.Is(err, plugins.ErrPageCapability), errors.Is(err, plugins.ErrPageNotBound):
		return conflict(err.Error())
	case errors.Is(err, plugins.ErrUnknownCommand):
		return bad(err.Error())
	case errors.As(err, &plugin):
		return &apiError{http.StatusBadGateway, plugin.Error()}
	case errors.Is(err, context.DeadlineExceeded):
		return &apiError{http.StatusGatewayTimeout, "the plugin did not answer in time"}
	}
	return &apiError{http.StatusBadGateway, "plugin unavailable: " + err.Error()}
}

func (p *pluginRoutes) page(w http.ResponseWriter, r *http.Request) error {
	record, host, err := p.boundPage(r)
	if err != nil {
		return err
	}
	view, err := host.RenderPage(r.Context(), record, r.PathValue("page"))
	if err != nil {
		return pageError(err)
	}
	writeHarnessJSON(w, view)
	return nil
}

func (p *pluginRoutes) pageCommand(w http.ResponseWriter, r *http.Request) error {
	record, host, err := p.boundPage(r)
	if err != nil {
		return err
	}
	var body struct {
		Command string          `json:"command"`
		Args    json.RawMessage `json:"args"`
	}
	if err := decodePluginBody(r, &body); err != nil {
		return err
	}
	if body.Command == "" {
		return bad(`a command needs {"command": string, "args"?: object}`)
	}
	result, err := host.PageCommand(r.Context(), record, r.PathValue("page"), body.Command, body.Args)
	if err != nil {
		return pageError(err)
	}
	writeHarnessJSON(w, struct {
		Result json.RawMessage `json:"result"`
	}{result})
	return nil
}

// streamPage sends a page event with the tree revision on connection and
// whenever it changes, and a data event for each source whose value or drop
// count changed, starting with every source. Each data event is a whole
// PageSource, so a reader that falls behind loses no state.
func (p *pluginRoutes) streamPage(w http.ResponseWriter, r *http.Request) error {
	record, host, err := p.boundPage(r)
	if err != nil {
		return err
	}
	page := r.PathValue("page")
	wake, stop, err := host.WatchPage(record, page)
	if err != nil {
		return pageError(err)
	}
	defer stop()
	control := http.NewResponseController(w)
	write := func(event string, v any) error {
		frame, err := json.Marshal(v)
		if err != nil {
			return err
		}
		_ = control.SetWriteDeadline(time.Now().Add(8 * time.Second))
		if _, err := w.Write([]byte("event: " + event + "\ndata: " + string(frame) + "\n\n")); err != nil {
			return err
		}
		return control.Flush()
	}
	sentTree := 0
	sent := map[string][2]int{}
	send := func() error {
		revision, sources, err := host.PageState(record, page)
		if err != nil {
			return err
		}
		if revision != sentTree {
			if err := write("page", struct {
				Revision int `json:"revision"`
			}{revision}); err != nil {
				return err
			}
			sentTree = revision
		}
		for _, source := range sources {
			mark := [2]int{source.Revision, source.Dropped}
			if last, ok := sent[source.Source]; ok && last == mark {
				continue
			}
			if err := write("data", source); err != nil {
				return err
			}
			sent[source.Source] = mark
		}
		return nil
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	if send() != nil {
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
			if _, err := w.Write([]byte(": heartbeat\n\n")); err != nil || control.Flush() != nil {
				return nil
			}
		}
	}
}
