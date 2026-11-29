package service

import (
	"net/http"
	"slices"
)

// routeMux is the service's ServeMux. It also records each registered pattern
// so the contract test can compare them with plugin-api/catalog/service-routes.json.
type routeMux struct {
	*http.ServeMux
	patterns []string
}

func newRouteMux() *routeMux { return &routeMux{ServeMux: http.NewServeMux()} }

func (m *routeMux) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.HandleFunc(pattern, handler)
}

// Routes lists the patterns registered on a handler that New returned, in
// registration order. It returns nil for any other handler.
func Routes(h http.Handler) []string {
	if m, ok := h.(*routeMux); ok {
		return slices.Clone(m.patterns)
	}
	return nil
}
