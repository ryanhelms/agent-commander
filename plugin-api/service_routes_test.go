package pluginapi_test

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"agentcommander/internal/hosted"
	"agentcommander/internal/service"
	"github.com/google/jsonschema-go/jsonschema"
)

type serviceRoute struct {
	Method       string                     `json:"method"`
	Path         string                     `json:"path"`
	Classes      []string                   `json:"classes"`
	Worker       string                     `json:"worker"`
	HostedScopes []string                   `json:"hosted_scopes"`
	Request      map[string]json.RawMessage `json:"request"`
	Response     map[string]json.RawMessage `json:"response"`
}

func (r serviceRoute) pattern() string { return r.Method + " " + r.Path }

// The table lists exactly the routes a running service registers, each with
// the auth classes and worker relation the service declares for it, and the
// hosted gateway's scopes match the table's.
func TestServiceRouteTableMatchesService(t *testing.T) {
	const file = "catalog/service-routes.json"
	if err := load(t, "service-routes").Validate(decode[any](t, file)); err != nil {
		t.Fatal(err)
	}
	table := decode[struct {
		Defs   map[string]any `json:"$defs"`
		Routes []serviceRoute `json:"routes"`
	}](t, file)

	handler, err := service.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	registered := service.Routes(handler)
	if len(registered) == 0 {
		t.Fatal("service.Routes found no routes")
	}
	declared := map[string]service.Route{}
	var registeredPatterns []string
	for _, route := range registered {
		declared[route.Pattern] = route
		registeredPatterns = append(registeredPatterns, route.Pattern)
	}
	var listed []string
	hostedScopes := map[string][]string{}
	for _, route := range table.Routes {
		listed = append(listed, route.pattern())
		if code, ok := declared[route.pattern()]; ok {
			var classes []string
			for _, class := range code.Classes {
				classes = append(classes, string(class))
			}
			if !slices.Equal(slices.Sorted(slices.Values(classes)), slices.Sorted(slices.Values(route.Classes))) || string(code.Worker) != route.Worker {
				t.Errorf("%s: the service declares %v (worker %q), the table lists %v (worker %q)", route.pattern(), classes, code.Worker, route.Classes, route.Worker)
			}
			if code.Hosted != (route.HostedScopes != nil) {
				t.Errorf("%s: the service admits hosted clients %v, the table lists hosted scopes %v", route.pattern(), code.Hosted, route.HostedScopes)
			}
		}
		if route.HostedScopes != nil {
			hostedScopes[route.pattern()] = route.HostedScopes
		}
		for side, body := range map[string]map[string]json.RawMessage{"request": route.Request, "response": route.Response} {
			if raw, ok := body["json"]; ok {
				checkShape(t, route.pattern()+" "+side, raw, table.Defs)
			}
		}
	}
	same(t, "service routes", listed, registeredPatterns)

	var forwarded []string
	for _, route := range hosted.Routes() {
		forwarded = append(forwarded, route.Pattern)
		if scopes, ok := hostedScopes[route.Pattern]; !ok || !slices.Equal(slices.Sorted(slices.Values(scopes)), slices.Sorted(slices.Values(route.Scopes))) {
			t.Errorf("%s: the gateway requires %v, the table lists %v", route.Pattern, route.Scopes, scopes)
		}
	}
	same(t, "hosted gateway routes", slices.Collect(maps.Keys(hostedScopes)), forwarded)
}

// checkShape resolves one embedded JSON Schema against the table's $defs.
func checkShape(t *testing.T, what string, raw json.RawMessage, defs map[string]any) {
	t.Helper()
	var shape map[string]any
	if err := json.Unmarshal(raw, &shape); err != nil {
		t.Errorf("%s: %v", what, err)
		return
	}
	shape["$defs"] = defs
	combined, _ := json.Marshal(shape)
	schema := new(jsonschema.Schema)
	if err := json.Unmarshal(combined, schema); err != nil {
		t.Errorf("%s: %v", what, err)
		return
	}
	if _, err := schema.Resolve(nil); err != nil {
		t.Errorf("%s: %v", what, err)
	}
}
