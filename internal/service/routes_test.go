package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/hosted"
	"agentcommander/internal/plugins"
)

// routeRequest fills a route pattern with the fixture's real run and worker,
// so a handler reached past the gate would find them. The deadline ends a
// stream or long poll that the gate failed to refuse.
func routeRequest(t *testing.T, route Route, run, worker, token string) *http.Request {
	method, path, _ := strings.Cut(route.Pattern, " ")
	path = strings.NewReplacer("{run}", run, "{worker}", worker).Replace(path)
	for strings.Contains(path, "{") {
		start := strings.Index(path, "{")
		end := strings.Index(path[start:], "}")
		path = path[:start] + "x-unknown" + path[start+end+1:]
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	t.Cleanup(cancel)
	r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader("{}"))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func TestEveryRouteDeclaresAnAuthClass(t *testing.T) {
	routes := Routes(newFixture(t).api)
	if len(routes) == 0 {
		t.Fatal("no routes registered")
	}
	for _, route := range routes {
		if len(route.Classes) == 0 {
			t.Errorf("%s declares no class", route.Pattern)
		}
		for _, class := range route.Classes {
			switch class {
			case ClassOwner, ClassWorker:
			case ClassPlugin:
				if _, path, _ := strings.Cut(route.Pattern, " "); path != pluginRoutePrefix+"{path...}" || len(route.Classes) != 1 {
					t.Errorf("%s uses the plugin class outside the contributed routes", route.Pattern)
				}
			case ClassDevice:
				if _, path, _ := strings.Cut(route.Pattern, " "); !strings.HasPrefix(path, deviceRoutePrefix) || len(route.Classes) != 1 {
					t.Errorf("%s uses the device class outside the device routes", route.Pattern)
				}
			default:
				t.Errorf("%s uses %s, which has no authenticator yet", route.Pattern, class)
			}
		}
		if slices.Contains(route.Classes, ClassWorker) != (route.Worker != "") {
			t.Errorf("%s: worker relation %q does not match classes %v", route.Pattern, route.Worker, route.Classes)
		}
	}
}

func TestWorkerTokenIsRefusedOnEveryOwnerRoute(t *testing.T) {
	f := newFixture(t)
	coordinator := f.run()
	worker := f.delegate(coordinator, "")
	owner := 0
	for _, route := range Routes(f.api) {
		if slices.Contains(route.Classes, ClassWorker) {
			continue
		}
		owner++
		for _, caller := range []LaunchSpec{coordinator, worker} {
			w := httptest.NewRecorder()
			f.api.ServeHTTP(w, routeRequest(t, route, caller.RunID, caller.ID, caller.Token))
			if w.Code != http.StatusForbidden {
				t.Errorf("%s with %s's token: got %d, expected 403: %s", route.Pattern, caller.ID, w.Code, w.Body.String())
			}
		}
	}
	if owner == 0 {
		t.Fatal("no owner routes found")
	}
}

func TestOwnerIsRefusedOnEveryWorkerOnlyRoute(t *testing.T) {
	f := newFixture(t)
	coordinator := f.run()
	for _, route := range Routes(f.api) {
		if slices.Contains(route.Classes, ClassOwner) || slices.Contains(route.Classes, ClassPlugin) {
			continue
		}
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, routeRequest(t, route, coordinator.RunID, coordinator.ID, ""))
		if w.Code != http.StatusForbidden {
			t.Errorf("%s without a token: got %d, expected 403: %s", route.Pattern, w.Code, w.Body.String())
		}
	}
}

// Only the hosted gateway builds a hosted context, and it forwards only its
// own routes. The gate refuses a hosted context everywhere else.
func TestHostedClientsAreAdmittedOnlyOnForwardedRoutes(t *testing.T) {
	var forwarded []string
	for _, route := range hosted.Routes() {
		forwarded = append(forwarded, route.Pattern)
	}
	var admitted []string
	for _, route := range Routes(newFixture(t).api) {
		auth := routeAuth{classes: route.Classes, worker: route.Worker}
		if admit(auth, route.Hosted, false, true, false) == nil {
			admitted = append(admitted, route.Pattern)
		}
		if admit(auth, route.Hosted, true, true, false) == nil {
			t.Errorf("%s admits a hosted request that carries a worker credential", route.Pattern)
		}
		if admit(auth, route.Hosted, false, true, true) == nil {
			t.Errorf("%s admits a hosted request that names a device", route.Pattern)
		}
	}
	slices.Sort(forwarded)
	slices.Sort(admitted)
	if !slices.Equal(forwarded, admitted) {
		t.Fatalf("hosted clients are admitted on %v, the gateway forwards %v", admitted, forwarded)
	}
}

func TestRouteRegistrationRequiresAnAuthenticatedClass(t *testing.T) {
	forwarded := hosted.Routes()[0].Pattern
	for name, register := range map[string]func(*routeMux){
		"no class": func(m *routeMux) { m.handle("GET /v1/x", routeAuth{}, nil) },
		"device":   func(m *routeMux) { m.handle("GET /v1/x", routeAuth{classes: []AuthClass{ClassDevice}}, nil) },
		"device and owner": func(m *routeMux) {
			m.handle("GET /v1/device/x", routeAuth{classes: []AuthClass{ClassDevice, ClassOwner}}, nil)
		},
		"plugin": func(m *routeMux) { m.handle("GET /v1/x", routeAuth{classes: []AuthClass{ClassPlugin}}, nil) },
		"plugin and owner": func(m *routeMux) {
			m.handle("GET /v1/plugins/{id}/{path...}", routeAuth{classes: []AuthClass{ClassPlugin, ClassOwner}}, nil)
		},
		"plugin on a kernel path": func(m *routeMux) { m.handle("GET /v1/plugins/{id}", pluginClass, nil) },
		"unknown class":           func(m *routeMux) { m.handle("GET /v1/x", routeAuth{classes: []AuthClass{"guest"}}, nil) },
		"worker, no relation":     func(m *routeMux) { m.handle("GET /v1/x", routeAuth{classes: []AuthClass{ClassWorker}}, nil) },
		"relation, no worker": func(m *routeMux) {
			m.handle("GET /v1/x", routeAuth{classes: []AuthClass{ClassOwner}, worker: WorkerSelf}, nil)
		},
		"hosted on worker route": func(m *routeMux) { m.handle(forwarded, ownerOrWorker(WorkerSelf), nil) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("registration did not panic")
				}
			}()
			register(newRouteMux())
		})
	}
}

// A plugin-class route admits the local owner only: a worker token and a
// hosted client are refused before the request can reach a plugin.
func TestPluginClassRoutesRefuseBearerAndHostedCallers(t *testing.T) {
	plugin := 0
	for _, route := range Routes(newFixture(t).api) {
		if !slices.Contains(route.Classes, ClassPlugin) {
			continue
		}
		plugin++
		auth := routeAuth{classes: route.Classes, worker: route.Worker}
		if admit(auth, route.Hosted, false, false, false) != nil {
			t.Errorf("%s refuses the owner", route.Pattern)
		}
		for name, refused := range map[string]error{
			"a worker token":                admit(auth, route.Hosted, true, false, false),
			"a hosted client":               admit(auth, route.Hosted, false, true, false),
			"a hosted client with a bearer": admit(auth, route.Hosted, true, true, false),
			"a device":                      admit(auth, route.Hosted, false, false, true),
		} {
			if refused == nil {
				t.Errorf("%s admits %s", route.Pattern, name)
			}
		}
	}
	if plugin != 5 {
		t.Fatalf("found %d plugin-class routes, expected one per method", plugin)
	}
}

// Every kernel route under /v1/plugins/{id}/ starts with a segment that
// install refuses in a contributed route, so a plugin can never collide with
// one. A new kernel route there fails this until it is reserved.
func TestKernelPluginRoutesUseReservedSegments(t *testing.T) {
	for _, route := range Routes(newFixture(t).api) {
		_, path, _ := strings.Cut(route.Pattern, " ")
		rest, ok := strings.CutPrefix(path, pluginRoutePrefix)
		if !ok || slices.Contains(route.Classes, ClassPlugin) {
			continue
		}
		first, _, _ := strings.Cut(rest, "/")
		if !slices.Contains(plugins.ReservedRouteSegments, first) {
			t.Errorf("%s: add %q to plugins.ReservedRouteSegments", route.Pattern, first)
		}
	}
	for _, route := range Routes(newFixture(t).api) {
		_, path, _ := strings.Cut(route.Pattern, " ")
		if rest, ok := strings.CutPrefix(path, "/v1/plugins/"); ok && !strings.HasPrefix(rest, "{id}") {
			first, _, _ := strings.Cut(rest, "/")
			if !slices.Contains(plugins.ReservedRouteSegments, first) {
				t.Errorf("%s: add %q to plugins.ReservedRouteSegments", route.Pattern, first)
			}
		}
	}
}

// A device request reaches only the device routes, and a device route admits
// nothing but a device request: the owner, a worker token and a hosted
// client are all refused there.
func TestDeviceClassRoutesAdmitOnlyTheDeviceAgent(t *testing.T) {
	device := 0
	for _, route := range Routes(newFixture(t).api) {
		auth := routeAuth{classes: route.Classes, worker: route.Worker}
		if !slices.Contains(route.Classes, ClassDevice) {
			if admit(auth, route.Hosted, false, false, true) == nil {
				t.Errorf("%s admits a device request", route.Pattern)
			}
			continue
		}
		device++
		if admit(auth, route.Hosted, false, false, true) != nil {
			t.Errorf("%s refuses the device agent", route.Pattern)
		}
		for name, refused := range map[string]error{
			"the owner":               admit(auth, route.Hosted, false, false, false),
			"a worker token":          admit(auth, route.Hosted, true, false, false),
			"a device with a bearer":  admit(auth, route.Hosted, true, false, true),
			"a hosted client":         admit(auth, route.Hosted, false, true, false),
			"a hosted client, device": admit(auth, route.Hosted, false, true, true),
		} {
			if refused == nil {
				t.Errorf("%s admits %s", route.Pattern, name)
			}
		}
	}
	if device != 3 {
		t.Fatalf("found %d device-class routes, expected 3", device)
	}
	// Through the gate: an owner page route refuses a device header, and a
	// malformed or repeated device header is refused everywhere.
	f := newFixture(t)
	for _, header := range [][]string{{"peer-1"}, {"bad peer"}, {"peer-1", "peer-2"}} {
		r := httptest.NewRequest(http.MethodGet, "/v1/plugins", nil)
		r.Header[deviceHeader] = header
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("GET /v1/plugins with device %v: %d", header, w.Code)
		}
	}
}
