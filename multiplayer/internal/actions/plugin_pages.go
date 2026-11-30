package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
)

// Declarative plugin pages travel as a variant of agent.watch, so the relay
// sees an ordinary Watch request and needs no new action, grant or schema.
// Execute has already checked the peer's current agent.watch grant on the
// addressed resource. A press also needs a current Control hand-over of that
// resource to the peer, which Config.Controlled reports.
//
// The owner device asks its Commander service on the device-class routes,
// naming the peer in the Agent-Commander-Device header, so the service
// serves declarative pages only and never an owner route. The service's
// answers are fixed words; the device turns each failure into a fixed
// refusal as well, so no local path or plugin message reaches the peer.

// pageProperties is the payload schema of the page variant.
const pageProperties = `"pages":{"type":"object","additionalProperties":false,"description":"List the owner's declarative plugin pages."},
"page":{"type":"object","additionalProperties":false,"required":["plugin","page"],"description":"Read one declarative plugin page, or press one of its commands.","properties":{
"plugin":{"type":"string","pattern":"^[a-z][a-z0-9_]*(\\.[a-z][a-z0-9_]*)+$","maxLength":64},
"page":{"type":"string","pattern":"^[a-z][a-z0-9_.:-]*$","maxLength":128},
"command":{"type":"string","pattern":"^[a-z][a-z0-9_.:-]*$","maxLength":128},
"args":{"type":"object"}}}`

type pageRequest struct {
	Plugin  string          `json:"plugin"`
	Page    string          `json:"page"`
	Command string          `json:"command,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
}

var (
	pluginID = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
	localID  = regexp.MustCompile(`^[a-z][a-z0-9_.:-]*$`)
)

// maxPageAnswer bounds what the owner's service may return for one page, as
// the service itself does.
const maxPageAnswer = 128 << 10

// devicePeerHeader names the peer a device-class request acts for.
const devicePeerHeader = "Agent-Commander-Device"

// pluginPage serves the page variant of agent.watch. in is nil for the list.
// A read may run again when Execute recovers a started receipt; a press may
// not, because it may already have reached the plugin, so its recovery is
// uncertain.
func pluginPage(ctx context.Context, cfg Config, req Request, in *pageRequest, recoverOnly bool) (json.RawMessage, error) {
	method, path := http.MethodGet, "/v1/device/plugins/pages"
	var body []byte
	if in != nil {
		if !pluginID.MatchString(in.Plugin) || len(in.Plugin) > 64 || !localID.MatchString(in.Page) || len(in.Page) > 128 ||
			(in.Command != "" && (!localID.MatchString(in.Command) || len(in.Command) > 128)) ||
			(in.Command == "" && len(in.Args) != 0) || (len(in.Args) != 0 && !bytes.HasPrefix(bytes.TrimSpace(in.Args), []byte("{"))) {
			return nil, ErrInvalid
		}
		path = "/v1/device/plugins/" + url.PathEscape(in.Plugin) + "/pages/" + url.PathEscape(in.Page)
		if in.Command != "" {
			if recoverOnly {
				return nil, ErrUncertain
			}
			if cfg.Controlled == nil || !cfg.Controlled(req.Peer, req.Resource) {
				return nil, ErrDenied
			}
			method, path = http.MethodPost, path+"/commands"
			press := map[string]any{"command": in.Command}
			if len(in.Args) != 0 {
				press["args"] = in.Args
			}
			body, _ = json.Marshal(press)
		}
	}
	client, e := commanderClient(cfg.CommanderSocket)
	if e != nil {
		return nil, e
	}
	defer client.CloseIdleConnections()
	hreq, e := http.NewRequestWithContext(ctx, method, "http://commander"+path, bytes.NewReader(body))
	if e != nil {
		return nil, ErrInvalid
	}
	hreq.Header.Set(devicePeerHeader, req.Peer)
	if body != nil {
		hreq.Header.Set("Content-Type", "application/json")
	}
	res, e := client.Do(hreq)
	if e != nil {
		return nil, ErrUnavailable
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(res.Body, maxPageAnswer+1))
	switch {
	case res.StatusCode == http.StatusNotFound:
		return nil, requestRefusal("the page is not available")
	case res.StatusCode == http.StatusBadRequest && in != nil && in.Command != "":
		return nil, requestRefusal("the page has no such command")
	case res.StatusCode != http.StatusOK || len(answer) > maxPageAnswer || !json.Valid(answer):
		return nil, ErrUnavailable
	}
	return json.RawMessage(bytes.TrimSpace(answer)), nil
}
