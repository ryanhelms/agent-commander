package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	pluginapi "agentcommander/plugin-api"
)

// MethodRouteRequest carries one request to a contributed route, host to
// plugin. Its params are a pluginapi.RouteRequest and its result is the JSON
// object the caller receives.
const MethodRouteRequest = "agentcommander/route/request"

// ReservedRouteSegments are the first path segments under /v1/plugins/{id}
// that the kernel owns. A contributed route may not start with one, so it
// never shadows or collides with a kernel route. The last five are kernel
// paths beside /v1/plugins/{id}; a dotted plugin ID never equals them, and
// they are reserved here too so the list names every kernel word.
var ReservedRouteSegments = []string{"log", "enable", "disable", "rollback", "pages", "contributions", "grants", "releases", "staged", "updates", "sharing"}

// Errors a contributed route returns, for the service to map to a status.
var (
	ErrNoRoute    = errors.New("the plugin contributes no route for this method and path")
	ErrRouteClass = errors.New("the route declares an auth class this host does not serve to HTTP callers")
)

// RouteRequestError is a request the host refused before it reached the
// plugin, such as a body that is not a JSON object or does not match the
// route's request_schema.
type RouteRequestError struct{ Err error }

func (e RouteRequestError) Error() string { return e.Err.Error() }
func (e RouteRequestError) Unwrap() error { return e.Err }

func reservedSegment(segment string) bool {
	for _, word := range ReservedRouteSegments {
		if strings.EqualFold(segment, word) {
			return true
		}
	}
	return false
}

func routeSegments(path string) []string { return strings.Split(strings.TrimPrefix(path, "/"), "/") }

func routeParam(segment string) (string, bool) {
	name, ok := strings.CutPrefix(segment, "{")
	if !ok {
		return "", false
	}
	return strings.CutSuffix(name, "}")
}

// routesOverlap reports whether one request could match both templates.
func routesOverlap(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		_, pa := routeParam(a[i])
		_, pb := routeParam(b[i])
		if !pa && !pb && a[i] != b[i] {
			return false
		}
	}
	return true
}

// checkRoutes applies the rules the manifest schema can't express to the
// contributed routes. Only the plugin class is served: the local owner calls
// the route and the kernel forwards it over the plugin's pipe. A worker or
// device class needs checks the kernel cannot make for a plugin's resource.
// A route may not start with a kernel segment, repeat a parameter, or match
// the same request as another route, so every request names one route.
func checkRoutes(routes []pluginapi.Route) error {
	for i, route := range routes {
		where := fmt.Sprintf("route %s %s", route.Method, route.Path)
		if route.Auth != pluginapi.RouteAuthPlugin {
			return fmt.Errorf("%s: auth %q is not served yet; contributed routes use the plugin class", where, route.Auth)
		}
		segments := routeSegments(route.Path)
		if reservedSegment(segments[0]) {
			return fmt.Errorf("%s: /%s belongs to the kernel's routes under /v1/plugins/{id}", where, segments[0])
		}
		names := map[string]bool{}
		for _, segment := range segments {
			if name, ok := routeParam(segment); ok {
				if names[name] {
					return fmt.Errorf("%s repeats the parameter {%s}", where, name)
				}
				names[name] = true
			}
		}
		for _, earlier := range routes[:i] {
			if earlier.Method == route.Method && routesOverlap(routeSegments(earlier.Path), segments) {
				return fmt.Errorf("%s matches the same requests as %s", where, earlier.Path)
			}
		}
		for name, schema := range map[string]json.RawMessage{"request_schema": route.RequestSchema, "response_schema": route.ResponseSchema} {
			if len(schema) != 0 {
				if _, err := resolveObjectSchema(schema); err != nil {
					return fmt.Errorf("%s: %s: %w", where, name, err)
				}
			}
		}
	}
	return nil
}

func (r Record) routes() []pluginapi.Route {
	if r.Contributes == nil {
		return nil
	}
	return r.Contributes.Routes
}

// matchRoute finds the record's route for a method and the request's path
// segments, already unescaped, under /v1/plugins/{id}. Install refuses
// overlapping routes, so at most one matches.
func matchRoute(routes []pluginapi.Route, method string, segments []string) (pluginapi.Route, map[string]string, bool) {
	if len(segments) == 0 || reservedSegment(segments[0]) {
		return pluginapi.Route{}, nil, false
	}
next:
	for _, route := range routes {
		if string(route.Method) != method {
			continue
		}
		template := routeSegments(route.Path)
		if len(template) != len(segments) {
			continue
		}
		params := map[string]string{}
		for i, segment := range template {
			if name, ok := routeParam(segment); ok {
				params[name] = segments[i]
			} else if segment != segments[i] {
				continue next
			}
		}
		return route, params, true
	}
	return pluginapi.Route{}, nil, false
}

// Route sends one request to a route the record contributes and returns the
// plugin's JSON object. segments are the unescaped path segments after
// /v1/plugins/{id}; body is the request body, empty or a JSON object. The
// caller has already admitted the request under the plugin class. The host
// forwards no headers and applies the route's schemas, the size limit and the
// deadline.
func (h *Host) Route(ctx context.Context, record Record, method string, segments []string, query map[string][]string, body []byte) (json.RawMessage, error) {
	route, params, ok := matchRoute(record.routes(), method, segments)
	if !ok {
		return nil, ErrNoRoute
	}
	if route.Auth != pluginapi.RouteAuthPlugin {
		return nil, ErrRouteClass
	}
	if len(record.Command) == 0 {
		return nil, ErrPageNotBound
	}
	if len(body) > h.limits.RouteBytes {
		return nil, RouteRequestError{fmt.Errorf("the request body exceeds %d bytes", h.limits.RouteBytes)}
	}
	request := pluginapi.RouteRequest{Method: pluginapi.RouteRequestMethod(method), Path: route.Path, Params: params, Query: query}
	if trimmed := bytes.TrimSpace(body); len(trimmed) != 0 && string(trimmed) != "null" {
		if trimmed[0] != '{' || !json.Valid(trimmed) {
			return nil, RouteRequestError{errors.New("the request body must be a JSON object")}
		}
		request.Body = trimmed
	}
	if len(route.RequestSchema) != 0 {
		document := request.Body
		if document == nil {
			document = json.RawMessage(`{}`)
		}
		if err := validateObject(route.RequestSchema, document); err != nil {
			return nil, RouteRequestError{fmt.Errorf("the request body does not match the route's request_schema: %w", err)}
		}
	}
	sup := h.pages(record)
	if sup == nil {
		return nil, ErrPageNotBound
	}
	ctx, cancel := context.WithTimeout(ctx, h.limits.Deadline)
	defer cancel()
	raw, err := sup.call(ctx, MethodRouteRequest, request)
	if err != nil {
		return nil, err
	}
	if len(raw) > h.limits.RouteBytes {
		return nil, PageError{fmt.Errorf("the route result exceeds %d bytes", h.limits.RouteBytes)}
	}
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, PageError{errors.New("the route result is not a JSON object")}
	}
	if len(route.ResponseSchema) != 0 {
		if err := validateObject(route.ResponseSchema, raw); err != nil {
			return nil, PageError{fmt.Errorf("the route result does not match its response_schema: %w", err)}
		}
	}
	return raw, nil
}

func validateObject(schema, document json.RawMessage) error {
	resolved, err := resolveObjectSchema(schema)
	if err != nil {
		return err
	}
	var value map[string]any
	if err := json.Unmarshal(document, &value); err != nil {
		return err
	}
	return resolved.Validate(value)
}
