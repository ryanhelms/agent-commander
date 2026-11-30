package service

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"agentcommander/internal/plugins"
)

// maxPluginRouteQuery and maxPluginRoutePath bound the query string and the
// escaped path after /v1/plugins/{id}/ that reach a plugin route.
const (
	maxPluginRouteQuery = 4 << 10
	maxPluginRoutePath  = 1 << 10
)

// registerContributed adds one catch-all per method for the routes plugins
// contribute under /v1/plugins/{id}/. Every kernel route under the same
// prefix is more specific, so the mux always prefers it, and install refuses
// a contributed route that starts with a kernel segment.
func (p *pluginRoutes) registerContributed(mux *routeMux) {
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		mux.handle(method+" "+pluginRoutePrefix+"{path...}", pluginClass, p.reportErrors(p.contributedRoute))
	}
}

// contributedRoute forwards one admitted request to the plugin that
// contributes the route, with agentcommander/route/request. No header
// reaches the plugin, and the plugin sets none on the response.
func (p *pluginRoutes) contributedRoute(w http.ResponseWriter, r *http.Request) error {
	if r.Method == http.MethodHead {
		return missing("route")
	}
	record, host, err := p.boundPage(r)
	if err != nil {
		return err
	}
	segments, ok := contributedSegments(r)
	if !ok {
		return missing("route")
	}
	if len(r.URL.RawQuery) > maxPluginRouteQuery {
		return bad("the query string is too long")
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return bad("invalid query string")
	}
	if len(query) == 0 {
		query = nil
	}
	// GET and DELETE take no body; any sent is not forwarded.
	var body []byte
	if r.Method != http.MethodGet && r.Method != http.MethodDelete {
		limit := int64(plugins.DefaultLimits.RouteBytes)
		if body, err = io.ReadAll(io.LimitReader(r.Body, limit+1)); err != nil {
			return bad("the request body could not be read")
		}
		if int64(len(body)) > limit {
			return &apiError{http.StatusRequestEntityTooLarge, "the request body exceeds the route's size limit"}
		}
	}
	result, err := host.Route(r.Context(), record, r.Method, segments, query, body)
	if err != nil {
		return routeError(err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(append(result, '\n'))
	return nil
}

// contributedSegments splits the escaped path after /v1/plugins/{id}/ into
// unescaped segments. It refuses an empty segment and one that unescapes to
// a slash, which would change how many segments the route sees.
func contributedSegments(r *http.Request) ([]string, bool) {
	rest, ok := strings.CutPrefix(r.URL.EscapedPath(), "/v1/plugins/"+r.PathValue("id")+"/")
	if !ok || rest == "" || len(rest) > maxPluginRoutePath {
		return nil, false
	}
	segments := strings.Split(rest, "/")
	for i, escaped := range segments {
		segment, err := url.PathUnescape(escaped)
		if err != nil || segment == "" || segment == "." || segment == ".." || strings.Contains(segment, "/") {
			return nil, false
		}
		segments[i] = segment
	}
	return segments, true
}

func routeError(err error) error {
	var request plugins.RouteRequestError
	switch {
	case errors.Is(err, plugins.ErrNoRoute):
		return missing("route")
	case errors.Is(err, plugins.ErrRouteClass):
		return &apiError{http.StatusForbidden, err.Error()}
	case errors.As(err, &request):
		return bad(request.Error())
	}
	return pageError(err)
}
