package service

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// deviceCall sends a device-class request for peer, or an owner request when
// peer is empty.
func deviceCall(f *fixture, method, path, peer, token string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	var data []byte
	if body != nil {
		data, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(data))
	if peer != "" {
		r.Header.Set(deviceHeader, peer)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	return w
}

// The service half of item 7.5: the device agent reads a declarative page
// and presses on it for a peer; nothing else reaches a device route, and a
// device request reaches nothing else.
func TestDeviceRoutesServeDeclarativePagesOnlyToTheDeviceAgent(t *testing.T) {
	f := installPagePlugin(t)
	const page = "/v1/device/plugins/fixture.pages/pages/fixture.pages.broker"
	f.call(http.MethodPost, "/v1/plugins/fixture.pages/sharing", "", map[string]bool{"share_pages": true}, http.StatusOK, "")

	w := deviceCall(f, http.MethodGet, "/v1/device/plugins/pages", "peer-7", "", nil)
	var list devicePageList
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Pages) != 1 ||
		list.Pages[0] != (DevicePage{Plugin: "fixture.pages", PluginName: "Pages", PluginVersion: "1.0.0", Page: "fixture.pages.broker", Title: "Broker"}) {
		t.Fatalf("list %d %s", w.Code, w.Body)
	}

	w = deviceCall(f, http.MethodGet, page, "peer-7", "", nil)
	var view pluginapi.PageView
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &view) != nil || len(view.Tree.Nodes) == 0 || len(view.Sources) != 2 {
		t.Fatalf("page %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), f.dir) {
		t.Fatalf("the page carries a local path: %s", w.Body)
	}

	w = deviceCall(f, http.MethodPost, page+"/commands", "peer-7", "", map[string]any{"command": "fixture.pages.push", "args": map[string]int{"count": 1}})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"sent":1`) {
		t.Fatalf("command %d %s", w.Code, w.Body)
	}

	// Errors are fixed words, with no plugin message or path.
	for path, want := range map[string]int{
		"/v1/device/plugins/fixture.pages/pages/fixture.pages.absent":  http.StatusNotFound,
		"/v1/device/plugins/fixture.absent/pages/fixture.pages.broker": http.StatusNotFound,
	} {
		if w := deviceCall(f, http.MethodGet, path, "peer-7", "", nil); w.Code != want || w.Body.String() != "{\"error\":\"page not found\"}\n" {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if w := deviceCall(f, http.MethodPost, page+"/commands", "peer-7", "", map[string]string{"command": "fixture.pages.unnamed"}); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "the page names no such command") {
		t.Errorf("unknown command: %d %s", w.Code, w.Body)
	}

	// The owner, a worker token and a device with a bearer are refused on
	// device routes; a device is refused on the owner's page routes.
	for name, w := range map[string]*httptest.ResponseRecorder{
		"owner on a device route":  deviceCall(f, http.MethodGet, page, "", "", nil),
		"bearer on a device route": deviceCall(f, http.MethodGet, page, "", "worker-token", nil),
		"device with a bearer":     deviceCall(f, http.MethodGet, page, "peer-7", "worker-token", nil),
		"device on the owner page": deviceCall(f, http.MethodGet, "/v1/plugins/fixture.pages/pages/fixture.pages.broker", "peer-7", "", nil),
		"device on a plugin route": deviceCall(f, http.MethodGet, "/v1/plugins/fixture.pages/status", "peer-7", "", nil),
	} {
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}

	// A disabled plugin's page is not available, in the same words.
	f.call(http.MethodPost, "/v1/plugins/fixture.pages/disable", "", nil, http.StatusOK, "")
	if w := deviceCall(f, http.MethodGet, page, "peer-7", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("disabled: %d %s", w.Code, w.Body)
	}
	if w := deviceCall(f, http.MethodGet, "/v1/device/plugins/pages", "peer-7", "", nil); !strings.Contains(w.Body.String(), `"pages":[]`) {
		t.Fatalf("disabled list: %s", w.Body)
	}
}

// A peer's read holds the page open for a while, so the plugin keeps its
// data current; reads renew the one hold, and it lapses when they stop.
func TestDeviceReadsHoldThePageOpenForALease(t *testing.T) {
	dir := installPagePlugin(t).dir
	host := plugins.NewHost(dir)
	t.Cleanup(host.Close)
	binding, err := newToolBinding(dir, ToolSource{Plugins: host})
	if err != nil {
		t.Fatal(err)
	}
	routes := newPluginRoutes(dir, binding, binding.refresh, nil)
	mux := newRouteMux()
	routes.register(mux)
	if _, err := plugins.SetSharePages(dir, "fixture.pages", true); err != nil {
		t.Fatal(err)
	}
	read := func(peer string) {
		r := httptest.NewRequest(http.MethodGet, "/v1/device/plugins/fixture.pages/pages/fixture.pages.broker", nil)
		r.Header.Set(deviceHeader, peer)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("read for %s: %d %s", peer, w.Code, w.Body)
		}
	}
	read("peer-7")
	read("peer-7")
	if n := routes.deviceHoldCount(); n != 1 {
		t.Fatalf("two reads by one peer hold %d pages", n)
	}
	read("peer-8")
	if n := routes.deviceHoldCount(); n != 2 {
		t.Fatalf("two peers hold %d pages", n)
	}
	// Expire the holds now rather than waiting out the lease.
	routes.device.mu.Lock()
	for _, hold := range routes.device.holds {
		hold.timer.Reset(time.Millisecond)
	}
	routes.device.mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for routes.deviceHoldCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d holds outlived their lease", routes.deviceHoldCount())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The owner's per-plugin switch: off by default, so a Watch grant on one
// worker sees nothing; only the owner turns it on; turning it off refuses
// the list, a read and a press, and ends held reads.
func TestDevicePagesNeedTheOwnersSharingSwitch(t *testing.T) {
	f := installPagePlugin(t)
	const page = "/v1/device/plugins/fixture.pages/pages/fixture.pages.broker"
	press := map[string]any{"command": "fixture.pages.push", "args": map[string]int{"count": 1}}
	unshared := func(when string) {
		t.Helper()
		if w := deviceCall(f, http.MethodGet, "/v1/device/plugins/pages", "peer-7", "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"pages":[]`) {
			t.Errorf("%s: list %d %s", when, w.Code, w.Body)
		}
		if w := deviceCall(f, http.MethodGet, page, "peer-7", "", nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: read %d %s", when, w.Code, w.Body)
		}
		if w := deviceCall(f, http.MethodPost, page+"/commands", "peer-7", "", press); w.Code != http.StatusNotFound {
			t.Errorf("%s: press %d %s", when, w.Code, w.Body)
		}
	}
	shareView := func() bool {
		var list PluginList
		if err := json.Unmarshal(f.call(http.MethodGet, "/v1/plugins", "", nil, http.StatusOK, ""), &list); err != nil || len(list.Plugins) != 1 {
			t.Fatalf("plugin list: %v %+v", err, list)
		}
		return list.Plugins[0].SharePages
	}
	unshared("by default")
	if shareView() {
		t.Fatal("the plugin list says shared by default")
	}

	// Only the owner sets it: a worker token or a device request is refused,
	// and the hosted gateway does not forward the route.
	const sharing = "/v1/plugins/fixture.pages/sharing"
	on := map[string]bool{"share_pages": true}
	for name, w := range map[string]*httptest.ResponseRecorder{
		"bearer": deviceCall(f, http.MethodPost, sharing, "", "worker-token", on),
		"device": deviceCall(f, http.MethodPost, sharing, "peer-7", "", on),
	} {
		if w.Code != http.StatusForbidden {
			t.Errorf("%s set sharing: %d %s", name, w.Code, w.Body)
		}
	}
	found := false
	for _, route := range Routes(f.api) {
		if route.Pattern == "POST /v1/plugins/{id}/sharing" {
			found = true
			if route.Hosted || admit(routeAuth{classes: route.Classes}, route.Hosted, false, true, false) == nil {
				t.Error("a hosted client can set sharing")
			}
		}
	}
	if !found {
		t.Fatal("the sharing route is not registered")
	}
	f.call(http.MethodPost, sharing, "", map[string]string{"share_pages": "yes"}, http.StatusBadRequest, "")
	f.call(http.MethodPost, "/v1/plugins/fixture.absent/sharing", "", on, http.StatusNotFound, "")
	unshared("after refused attempts")

	var list PluginList
	if err := json.Unmarshal(f.call(http.MethodPost, sharing, "", on, http.StatusOK, ""), &list); err != nil || !list.Plugins[0].SharePages {
		t.Fatalf("turn on: %v %+v", err, list)
	}
	if w := deviceCall(f, http.MethodGet, page, "peer-7", "", nil); w.Code != http.StatusOK {
		t.Fatalf("shared read: %d %s", w.Code, w.Body)
	}
	if w := deviceCall(f, http.MethodPost, page+"/commands", "peer-7", "", press); w.Code != http.StatusOK {
		t.Fatalf("shared press: %d %s", w.Code, w.Body)
	}
	f.call(http.MethodPost, sharing, "", map[string]bool{"share_pages": false}, http.StatusOK, "")
	unshared("after turning it off")
	if shareView() {
		t.Fatal("the plugin list still says shared")
	}
}

// Turning sharing off ends the holds peers have on the plugin's pages.
func TestTurningSharingOffEndsHeldReads(t *testing.T) {
	dir := installPagePlugin(t).dir
	host := plugins.NewHost(dir)
	t.Cleanup(host.Close)
	binding, err := newToolBinding(dir, ToolSource{Plugins: host})
	if err != nil {
		t.Fatal(err)
	}
	routes := newPluginRoutes(dir, binding, binding.refresh, nil)
	mux := newRouteMux()
	routes.register(mux)
	serve := func(method, path, peer string, body any) int {
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(data))
		if peer != "" {
			r.Header.Set(deviceHeader, peer)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	serve(http.MethodPost, "/v1/plugins/fixture.pages/sharing", "", map[string]bool{"share_pages": true})
	if code := serve(http.MethodGet, "/v1/device/plugins/fixture.pages/pages/fixture.pages.broker", "peer-7", nil); code != http.StatusOK || routes.deviceHoldCount() != 1 {
		t.Fatalf("read %d, holds %d", code, routes.deviceHoldCount())
	}
	if code := serve(http.MethodPost, "/v1/plugins/fixture.pages/sharing", "", map[string]bool{"share_pages": false}); code != http.StatusOK || routes.deviceHoldCount() != 0 {
		t.Fatalf("turn off %d, holds %d", code, routes.deviceHoldCount())
	}
}
