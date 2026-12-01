package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"agentcommander/internal/hosted"
)

type ownerUnixKey struct{}

// LocalConnContext marks HTTP connections accepted by the private Unix listener.
func LocalConnContext(ctx context.Context, conn net.Conn) context.Context {
	if _, ok := conn.(*net.UnixConn); ok {
		return context.WithValue(ctx, ownerUnixKey{}, true)
	}
	return ctx
}

func requireOwnerUnix(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(ownerUnixKey{}) != true {
			respondError(w, denied())
			return
		}
		handler(w, r)
	}
}

// AuthClass names a kind of caller a route accepts. The catalog in
// plugin-api/catalog/service-routes.json lists the same classes per route.
type AuthClass string

const (
	// ClassOwner is the local owner socket with no Authorization header: the
	// cockpit, the CLI and runner processes. The hosted gateway's forwarded
	// routes also accept its OAuth clients under this class.
	ClassOwner AuthClass = "owner"
	// ClassWorker is a managed worker's bearer token. The route's relation
	// says which worker; the handler checks it against the resource.
	ClassWorker AuthClass = "worker"
	// ClassDevice is the device agent asking for a remote peer, on the
	// owner socket with the deviceHeader naming that peer and no
	// Authorization header. The socket's file permissions authenticate the
	// device agent, as they do the owner; the class confines it. The device
	// agent checks the peer's current Watch or Control grant before each
	// request, and a device request reaches only device routes, which live
	// under deviceRoutePrefix alone and serve only what may leave this Mac.
	ClassDevice AuthClass = "device"
	// ClassPlugin is a route a plugin contributes under /v1/plugins/{id}/.
	// A plugin holds no credential and never calls the service over HTTP; its
	// pipe is its principal. The gate admits the local owner, as on an owner
	// route, and the kernel forwards the request to the plugin over its pipe.
	// Only the kernel's routes under pluginRoutePrefix may use the class, and
	// never with another class.
	ClassPlugin AuthClass = "plugin"
)

// pluginRoutePrefix is where every plugin-class route lives.
const pluginRoutePrefix = "/v1/plugins/{id}/"

// deviceRoutePrefix is where every device-class route lives.
const deviceRoutePrefix = "/v1/device/"

// deviceHeader names the remote peer a device-class request acts for.
const deviceHeader = "Agent-Commander-Device"

// devicePeer matches the device agent's peer identifiers.
var devicePeer = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]{0,127}$`)

type deviceKey struct{}

// deviceFrom returns the remote peer of a device-class request, or "".
func deviceFrom(ctx context.Context) string {
	peer, _ := ctx.Value(deviceKey{}).(string)
	return peer
}

// WorkerRelation says which worker token the worker class means on a route.
type WorkerRelation string

const (
	WorkerSelf        WorkerRelation = "self"
	WorkerSupervisor  WorkerRelation = "supervisor"
	WorkerCoordinator WorkerRelation = "coordinator"
	WorkerProject     WorkerRelation = "project"
)

// routeAuth is the auth a route declares when it registers.
type routeAuth struct {
	classes []AuthClass
	worker  WorkerRelation
}

var (
	ownerOnly   = routeAuth{classes: []AuthClass{ClassOwner}}
	pluginClass = routeAuth{classes: []AuthClass{ClassPlugin}}
)

func workerOnly(relation WorkerRelation) routeAuth {
	return routeAuth{classes: []AuthClass{ClassWorker}, worker: relation}
}

func ownerOrWorker(relation WorkerRelation) routeAuth {
	return routeAuth{classes: []AuthClass{ClassOwner, ClassWorker}, worker: relation}
}

func (a routeAuth) accepts(class AuthClass) bool { return slices.Contains(a.classes, class) }

// Route is one registered service route and the auth it declared.
type Route struct {
	Pattern string
	Classes []AuthClass
	// Worker is the relation the worker class means, or "" without it.
	Worker WorkerRelation
	// Hosted is true when the hosted gateway forwards the route.
	Hosted bool
}

// routeMux is the service's router. Every route registers with an auth
// class, and the class is checked before the handler runs. The mux records
// each route so the contract test can compare them with the catalog.
type routeMux struct {
	mux       *http.ServeMux
	routes    []Route
	forwarded map[string]bool
}

func newRouteMux() *routeMux {
	forwarded := map[string]bool{}
	for _, route := range hosted.Routes() {
		forwarded[route.Pattern] = true
	}
	return &routeMux{mux: http.NewServeMux(), forwarded: forwarded}
}

func (m *routeMux) ServeHTTP(w http.ResponseWriter, r *http.Request) { m.mux.ServeHTTP(w, r) }

// handle registers a route with its declared auth. It panics on a route
// without a class, with a class nothing can authenticate yet, or with a
// worker relation that does not match its classes.
func (m *routeMux) handle(pattern string, auth routeAuth, handler http.HandlerFunc) {
	if len(auth.classes) == 0 {
		panic(fmt.Sprintf("service route %s declares no auth class", pattern))
	}
	for _, class := range auth.classes {
		switch class {
		case ClassOwner, ClassWorker:
		case ClassPlugin:
			_, path, _ := strings.Cut(pattern, " ")
			if len(auth.classes) != 1 || !strings.HasPrefix(path, pluginRoutePrefix) {
				panic(fmt.Sprintf("service route %s: the plugin class is only for routes under %s, alone", pattern, pluginRoutePrefix))
			}
		case ClassDevice:
			_, path, _ := strings.Cut(pattern, " ")
			if len(auth.classes) != 1 || !strings.HasPrefix(path, deviceRoutePrefix) {
				panic(fmt.Sprintf("service route %s: the device class is only for routes under %s, alone", pattern, deviceRoutePrefix))
			}
		default:
			panic(fmt.Sprintf("service route %s: unknown auth class %q", pattern, class))
		}
	}
	switch auth.worker {
	case "":
		if auth.accepts(ClassWorker) {
			panic(fmt.Sprintf("service route %s accepts workers without saying which", pattern))
		}
	case WorkerSelf, WorkerSupervisor, WorkerCoordinator, WorkerProject:
		if !auth.accepts(ClassWorker) {
			panic(fmt.Sprintf("service route %s names a worker relation without the worker class", pattern))
		}
	default:
		panic(fmt.Sprintf("service route %s: unknown worker relation %q", pattern, auth.worker))
	}
	forwarded := m.forwarded[pattern]
	if forwarded && (!auth.accepts(ClassOwner) || auth.accepts(ClassWorker)) {
		panic(fmt.Sprintf("hosted route %s must be owner only", pattern))
	}
	m.routes = append(m.routes, Route{Pattern: pattern, Classes: slices.Clone(auth.classes), Worker: auth.worker, Hosted: forwarded})
	m.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		_, credential := r.Header["Authorization"]
		peers, device := r.Header[deviceHeader]
		if device && (len(peers) != 1 || !devicePeer.MatchString(peers[0])) {
			respondError(w, denied())
			return
		}
		if err := admit(auth, forwarded, credential, hosted.From(r.Context()) != nil, device); err != nil {
			respondError(w, err)
			return
		}
		if device {
			r = r.WithContext(context.WithValue(r.Context(), deviceKey{}, peers[0]))
		}
		handler(w, r)
	})
}

// admit checks the caller's kind against the route's classes before the
// handler reads the body or takes the service lock. A worker credential is
// checked for validity by requestActor, and its relation by the handler. A
// plugin-class route admits the owner only, so a bearer or hosted request
// never reaches a plugin. A device request reaches device routes only, and
// a device route admits nothing else.
func admit(auth routeAuth, forwarded, credential, hostedClient, device bool) error {
	switch {
	case hostedClient:
		// The gateway strips the bearer, so a hosted request never carries one.
		if credential || device || !forwarded {
			return denied()
		}
	case credential:
		if device || !auth.accepts(ClassWorker) {
			return denied()
		}
	case device:
		if !auth.accepts(ClassDevice) {
			return denied()
		}
	default:
		if !auth.accepts(ClassOwner) && !auth.accepts(ClassPlugin) {
			return denied()
		}
	}
	return nil
}

// Routes lists the routes registered on a handler that New returned, in
// registration order. It returns nil for any other handler.
func Routes(h http.Handler) []Route {
	if m, ok := h.(*routeMux); ok {
		routes := slices.Clone(m.routes)
		for i := range routes {
			routes[i].Classes = slices.Clone(routes[i].Classes)
		}
		return routes
	}
	return nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
