package plugins

import (
	"strings"
	"testing"

	pluginapi "agentcommander/plugin-api"
)

func TestManifestRoutesAndSubscriptionsAreChecked(t *testing.T) {
	manifest := func(capabilities, contributes string, runtime bool) string {
		m := `{"schema":2,"id":"acme.x","version":"1.0.0","api":"1","name":"X"`
		if runtime {
			m += `,"runtime":{"command":["x"]}`
		}
		return m + `,"capabilities":{` + capabilities + `},"contributes":{` + contributes + `}}`
	}
	route := func(method, path, auth string) string {
		return `{"method":"` + method + `","path":"` + path + `","auth":"` + auth + `"}`
	}
	good := manifest(`"events":["workspace.*"]`, `"routes":[`+route("GET", "/items/{item}", "plugin")+`,`+route("POST", "/items/{item}", "plugin")+`,`+
		route("GET", "/items/{item}/notes", "plugin")+`],"events":[{"topic":"workspace.changed","direction":"subscribe"},{"topic":"acme.x.done","direction":"publish"}]`, true)
	if _, err := ParseManifest([]byte(good)); err != nil {
		t.Fatalf("a good manifest was refused: %v", err)
	}
	for name, tc := range map[string]struct{ manifest, want string }{
		"owner class":         {manifest(``, `"routes":[`+route("GET", "/a", "owner")+`]`, true), "plugin class"},
		"worker class":        {manifest(``, `"routes":[`+route("GET", "/a", "worker")+`]`, true), "plugin class"},
		"kernel segment":      {manifest(``, `"routes":[`+route("GET", "/pages/x", "plugin")+`]`, true), "kernel"},
		"kernel, other case":  {manifest(``, `"routes":[`+route("GET", "/Enable", "plugin")+`]`, true), "kernel"},
		"repeated parameter":  {manifest(``, `"routes":[`+route("GET", "/{a}/{a}", "plugin")+`]`, true), "repeats"},
		"overlapping routes":  {manifest(``, `"routes":[`+route("GET", "/items/new", "plugin")+`,`+route("GET", "/items/{item}", "plugin")+`]`, true), "same requests"},
		"bad request schema":  {manifest(``, `"routes":[{"method":"POST","path":"/a","auth":"plugin","request_schema":{"type":"array"}}]`, true), "request_schema"},
		"uncovered topic":     {manifest(`"events":["run.*"]`, `"events":[{"topic":"workspace.changed","direction":"subscribe"}]`, true), "capabilities.events"},
		"wider than declared": {manifest(`"events":["workspace.changed"]`, `"events":[{"topic":"workspace.*","direction":"subscribe"}]`, true), "capabilities.events"},
		"no runtime":          {manifest(`"events":["workspace.*"]`, `"events":[{"topic":"workspace.changed","direction":"subscribe"}]`, false), "runtime"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseManifest([]byte(tc.manifest))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, expected an error naming %q", err, tc.want)
			}
		})
	}
}

func TestMatchRouteBindsParametersAndRefusesKernelSegments(t *testing.T) {
	routes := []pluginapi.Route{
		{Method: "GET", Path: "/items/{item}", Auth: pluginapi.RouteAuthPlugin},
		{Method: "GET", Path: "/items/{item}/notes/{note}", Auth: pluginapi.RouteAuthPlugin},
		{Method: "GET", Path: "/enable", Auth: pluginapi.RouteAuthPlugin},
	}
	route, params, ok := matchRoute(routes, "GET", []string{"items", "7", "notes", "n1"})
	if !ok || route.Path != "/items/{item}/notes/{note}" || params["item"] != "7" || params["note"] != "n1" {
		t.Fatalf("matched %v %v %v", route, params, ok)
	}
	for _, miss := range []struct {
		method   string
		segments []string
	}{
		{"POST", []string{"items", "7"}},
		{"GET", []string{"items"}},
		{"GET", []string{"items", "7", "notes"}},
		{"GET", []string{"enable"}},
		{"GET", nil},
	} {
		if _, _, ok := matchRoute(routes, miss.method, miss.segments); ok {
			t.Errorf("%s %v matched", miss.method, miss.segments)
		}
	}
}
