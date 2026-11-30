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
			if class != ClassOwner && class != ClassWorker {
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
		if slices.Contains(route.Classes, ClassOwner) {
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
		if admit(auth, route.Hosted, false, true) == nil {
			admitted = append(admitted, route.Pattern)
		}
		if admit(auth, route.Hosted, true, true) == nil {
			t.Errorf("%s admits a hosted request that carries a worker credential", route.Pattern)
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
		"no class":            func(m *routeMux) { m.handle("GET /v1/x", routeAuth{}, nil) },
		"device":              func(m *routeMux) { m.handle("GET /v1/x", routeAuth{classes: []AuthClass{ClassDevice}}, nil) },
		"plugin":              func(m *routeMux) { m.handle("GET /v1/x", routeAuth{classes: []AuthClass{ClassPlugin}}, nil) },
		"unknown class":       func(m *routeMux) { m.handle("GET /v1/x", routeAuth{classes: []AuthClass{"guest"}}, nil) },
		"worker, no relation": func(m *routeMux) { m.handle("GET /v1/x", routeAuth{classes: []AuthClass{ClassWorker}}, nil) },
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
