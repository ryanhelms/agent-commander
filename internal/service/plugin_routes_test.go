package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/events"
	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// installFixturePlugins installs each manifest with this test binary serving
// as pluginfixture, and returns a service bound to them through one host.
func installFixturePlugins(t *testing.T, manifests ...map[string]any) *fixture {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(pageFixtureMode, "pages")
	for _, manifest := range manifests {
		pkg := t.TempDir()
		if err := os.MkdirAll(filepath.Join(pkg, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkg, "bin", "server"), program, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest["schema"], manifest["version"], manifest["api"] = 2, "1.0.0", "1"
		manifest["runtime"] = map[string]any{"command": []string{"bin/server"}, "env_allow": []string{pageFixtureMode}}
		raw, _ := json.Marshal(manifest)
		if err := os.WriteFile(filepath.Join(pkg, plugins.ManifestName), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := plugins.Install(context.Background(), dir, pkg, plugins.InstallOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	host := plugins.NewHost(dir)
	t.Cleanup(host.Close)
	f := &fixture{t: t, dir: dir, p: recorder{make(chan LaunchSpec, 10), make(chan string, 10)}}
	if f.api, err = NewWithTools(dir, f.p, ToolSource{Plugins: host}); err != nil {
		t.Fatal(err)
	}
	return f
}

type routeAnswer struct {
	Request pluginapi.RouteRequest `json:"request"`
	Events  []string               `json:"events"`
}

func (f *fixture) route(method, path, token string, input any, code int) routeAnswer {
	f.t.Helper()
	var answer routeAnswer
	if body := f.call(method, path, token, input, code, ""); code == http.StatusOK {
		if err := json.Unmarshal(body, &answer); err != nil {
			f.t.Fatal(err)
		}
	}
	return answer
}

// The plan's acceptance check for item 3.5: a fixture route answers its
// owner, and an event outside the plugin's capabilities never reaches it.
func TestPluginRoutesAnswerTheOwnerAndEventsFollowCapabilities(t *testing.T) {
	routes := []any{
		map[string]any{"path": "/events", "method": "GET", "auth": "plugin"},
		map[string]any{"path": "/items/{item}", "method": "POST", "auth": "plugin",
			"request_schema": map[string]any{"type": "object", "required": []string{"name"}, "properties": map[string]any{"name": map[string]any{"type": "string"}}}},
	}
	f := installFixturePlugins(t,
		map[string]any{
			"id": "fixture.watch", "name": "Watch",
			"capabilities": map[string]any{"events": []string{"workspace.*"}},
			"contributes":  map[string]any{"routes": routes, "events": []any{map[string]any{"topic": "workspace.*", "direction": "subscribe"}}},
		},
		map[string]any{
			"id": "fixture.narrow", "name": "Narrow",
			"capabilities": map[string]any{"events": []string{"fixture.narrow.*"}},
			"contributes":  map[string]any{"routes": routes, "events": []any{map[string]any{"topic": "fixture.narrow.*", "direction": "subscribe"}}},
		},
	)

	answer := f.route(http.MethodPost, "/v1/plugins/fixture.watch/items/a%20b?verbose=1", "", map[string]string{"name": "first"}, http.StatusOK)
	if answer.Request.Path != "/items/{item}" || answer.Request.Params["item"] != "a b" || answer.Request.Query["verbose"][0] != "1" || string(answer.Request.Body) != `{"name":"first"}` {
		t.Fatalf("the plugin received %+v", answer.Request)
	}
	f.call(http.MethodPost, "/v1/plugins/fixture.watch/items/a", "", map[string]int{"name": 1}, http.StatusBadRequest, "")
	f.call(http.MethodPost, "/v1/plugins/fixture.watch/items/a", "", []int{1}, http.StatusBadRequest, "")
	f.call(http.MethodGet, "/v1/plugins/fixture.watch/items/a", "", nil, http.StatusNotFound, "")
	f.call(http.MethodGet, "/v1/plugins/fixture.watch/absent", "", nil, http.StatusNotFound, "")
	f.call(http.MethodGet, "/v1/plugins/fixture.watch/items%2Fa", "", nil, http.StatusNotFound, "")
	f.call(http.MethodGet, "/v1/plugins/fixture.absent/events", "", nil, http.StatusNotFound, "")
	f.call(http.MethodGet, "/v1/plugins/fixture.watch/events", "worker-token", nil, http.StatusForbidden, "")
	f.call(http.MethodGet, "/v1/plugins/fixture.watch/log", "", nil, http.StatusOK, "")

	// A run commits the workspace (workspace.changed); its output is
	// workspace.output, which the kernel never gives a plugin.
	coordinator := f.run()
	f.call("POST", "/v1/workers/"+coordinator.ID+"/output", coordinator.Token, map[string]string{"text": "hello"}, 200, "")
	f.run()
	deadline := time.Now().Add(5 * time.Second)
	for {
		events := f.route(http.MethodGet, "/v1/plugins/fixture.watch/events", "", nil, http.StatusOK).Events
		if len(events) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("workspace.changed never reached the subscribed plugin")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if events := f.route(http.MethodGet, "/v1/plugins/fixture.watch/events", "", nil, http.StatusOK).Events; slices.ContainsFunc(events, func(e string) bool { return e != "workspace.changed" }) {
		t.Fatalf("the plugin received %v; only workspace.changed is exposed", events)
	}
	if events := f.route(http.MethodGet, "/v1/plugins/fixture.narrow/events", "", nil, http.StatusOK).Events; len(events) != 0 {
		t.Fatalf("a plugin without the workspace capability received %v", events)
	}

	f.call(http.MethodPost, "/v1/plugins/fixture.watch/disable", "", nil, http.StatusOK, "")
	f.call(http.MethodGet, "/v1/plugins/fixture.watch/events", "", nil, http.StatusNotFound, "")
}

// The kernel's own routes under /v1/plugins/{id} win over a contributed
// route, and install refuses a route that would collide with one.
func TestContributedRoutesCannotShadowKernelRoutes(t *testing.T) {
	for _, segment := range plugins.ReservedRouteSegments {
		manifest := `{"schema":2,"id":"acme.x","version":"1.0.0","api":"1","name":"X","runtime":{"command":["x"]},` +
			`"contributes":{"routes":[{"path":"/` + segment + `","method":"GET","auth":"plugin"}]}}`
		if _, err := plugins.ParseManifest([]byte(manifest)); err == nil || !strings.Contains(err.Error(), "kernel") {
			t.Errorf("a route at /%s was accepted: %v", segment, err)
		}
	}
}

// The filter every delivery passes: the kernel's allowlist, a subscription,
// and a consented capability, with the payload removed.
func TestPluginEventFilterSelectsAndRedacts(t *testing.T) {
	record := func(capabilities, subscriptions []string, consent *plugins.Consent) plugins.Record {
		var entries []pluginapi.Event
		for _, topic := range subscriptions {
			entries = append(entries, pluginapi.Event{Topic: topic, Direction: pluginapi.EventDirectionSubscribe})
		}
		return plugins.Record{
			ID: "acme.x", Command: []string{"x"}, Consent: consent,
			Capabilities: &pluginapi.ManifestV2Capabilities{Events: capabilities},
			Contributes:  &pluginapi.ManifestV2Contributes{Events: entries},
		}
	}
	consented := func(patterns ...string) *plugins.Consent {
		c := &plugins.Consent{}
		for _, p := range patterns {
			c.Capabilities = append(c.Capabilities, plugins.ConsentItem{Kind: plugins.ConsentEvents, Value: p})
		}
		return c
	}
	payload := json.RawMessage(`{"run":"run-1","detail":"kernel only"}`)
	for name, tc := range map[string]struct {
		record plugins.Record
		topic  string
		want   bool
	}{
		"subscribed and consented":             {record([]string{"workspace.*"}, []string{"workspace.*"}, nil), "workspace.changed", true},
		"not on the kernel allowlist":          {record([]string{"workspace.*"}, []string{"workspace.*"}, nil), "workspace.output", false},
		"subscription wider than capability":   {record([]string{"workspace.output"}, []string{"workspace.*"}, nil), "workspace.changed", false},
		"capability without consent":           {record([]string{"workspace.*"}, []string{"workspace.*"}, consented("run.*")), "workspace.changed", false},
		"capability with consent":              {record([]string{"workspace.*"}, []string{"workspace.changed"}, consented("workspace.*")), "workspace.changed", true},
		"declared capability, no subscription": {record([]string{"workspace.*"}, nil, nil), "workspace.changed", false},
		"no process":                           {plugins.Record{ID: "acme.x", Capabilities: &pluginapi.ManifestV2Capabilities{Events: []string{"workspace.*"}}, Contributes: &pluginapi.ManifestV2Contributes{Events: []pluginapi.Event{{Topic: "workspace.*", Direction: pluginapi.EventDirectionSubscribe}}}}, "workspace.changed", false},
	} {
		t.Run(name, func(t *testing.T) {
			delivered, ok := pluginEventFilter(tc.record.Receiver())(events.Event{Topic: tc.topic, Payload: payload})
			if ok != tc.want {
				t.Fatalf("delivered %v, expected %v", ok, tc.want)
			}
			if ok && (delivered.Topic != tc.topic || delivered.Payload != nil) {
				t.Fatalf("delivered %+v; the payload must be removed", delivered)
			}
		})
	}
}

// A plugin-class request with a bearer never reaches a plugin's handler.
func TestContributedRouteRefusesBearerBeforeLookup(t *testing.T) {
	f := newFixture(t)
	r := httptest.NewRequest(http.MethodGet, "/v1/plugins/acme.x/anything", nil)
	r.Header.Set("Authorization", "Bearer x")
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}
