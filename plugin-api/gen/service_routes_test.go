package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServiceRoutesUseDeclaredOwnerClassAndFixedMethod(t *testing.T) {
	repository := t.TempDir()
	file := filepath.Join(repository, serviceRouteCatalog)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	const catalog = `{
		"$defs": {"opaque": {"type": "object"}},
		"routes": [
			{"method":"GET","path":"/v1/tasks/{id}","classes":["owner","worker"]},
			{"method":"POST","path":"/v1/tasks/{id}","classes":["owner"],"request":{"none":true}},
			{"method":"GET","path":"/v1/tasks/{id}/events","classes":["owner"],"response":{"stream":"text/event-stream"}},
			{"method":"GET","path":"/v1/tasks/{id}/wait","classes":["owner"],"response":{"stream":"long-poll"}},
			{"method":"GET","path":"/v1/tasks/{id}/files/{path...}","classes":["owner"]},
			{"method":"GET","path":"/v1/--/1/{let}/{inout}","classes":["owner"]},
			{"method":"GET","path":"/v1/worker-only","classes":["worker"]},
			{"method":"GET","path":"/v1/device-only","classes":["device"]},
			{"method":"GET","path":"/v1/client-only","classes":["client"]},
			{"method":"GET","path":"/v1/plugins/{id}/{path...}","classes":["plugin"],"today":{"accepts":["owner"]}}
		]
	}`
	if err := os.WriteFile(file, []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	if err := generateServiceRoutes(repository, files); err != nil {
		t.Fatal(err)
	}
	swift := string(files[serviceRoutesSwift])
	for _, want := range []string{
		"static func getTasksID(`id` idValue: String) -> ServiceRoute",
		"static func postTasksID(`id` idValue: String) -> ServiceRoute",
		`ServiceRoute(method: "GET", path: "/v1/tasks/\(ServiceRoute.pathSegment(idValue))", isEventStream: false)`,
		`ServiceRoute(method: "POST", path: "/v1/tasks/\(ServiceRoute.pathSegment(idValue))", isEventStream: false)`,
		`ServiceRoute(method: "GET", path: "/v1/tasks/\(ServiceRoute.pathSegment(idValue))/events", isEventStream: true)`,
		`ServiceRoute(method: "GET", path: "/v1/tasks/\(ServiceRoute.pathSegment(idValue))/wait", isEventStream: false)`,
		"static func getTasksIDFilesPath(`id` idValue: String, `path` pathValue: [String]) -> ServiceRoute",
		`/files/\(pathValue.map(ServiceRoute.pathSegment).joined(separator: "/"))`,
		"static func getDashDash1LetInout(`let` letValue: String, `inout` inoutValue: String) -> ServiceRoute",
	} {
		if !strings.Contains(swift, want) {
			t.Errorf("missing %q in generated Swift", want)
		}
	}
	for _, excluded := range []string{"WorkerOnly", "DeviceOnly", "ClientOnly", "getPlugins"} {
		if strings.Contains(swift, excluded) {
			t.Errorf("non-owner declaration leaked into generated Swift: %s", excluded)
		}
	}
}

func TestServiceRoutesRejectInvalidTemplates(t *testing.T) {
	for _, test := range []struct {
		method, path, diagnostic string
	}{
		{"get", "/v1/items", "unsupported method"},
		{"GET", "/v2/items", "must begin with /v1/"},
		{"GET", "/v1/items//settings", "invalid path segment"},
		{"GET", "/v1/items?owner=true", "invalid path segment"},
		{"GET", "/v1/items/{id", "invalid path segment"},
		{"GET", "/v1/items/{id}/{id}", "duplicate path parameter"},
		{"GET", "/v1/items/{path...}/settings", "must be last"},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			route := serviceRoute{Method: test.method, Path: test.path, Classes: []string{"owner"}}
			_, err := writeServiceRoutes([]serviceRoute{route})
			if err == nil || !strings.Contains(err.Error(), test.diagnostic) {
				t.Fatalf("want %q, got %v", test.diagnostic, err)
			}
		})
	}
}

func TestServiceRoutesReportBothPatternsOnNameCollision(t *testing.T) {
	_, err := writeServiceRoutes([]serviceRoute{
		{Method: "GET", Path: "/v1/thing/{id}", Classes: []string{"owner"}},
		{Method: "GET", Path: "/v1/thing/id", Classes: []string{"owner"}},
	})
	if err == nil || !strings.Contains(err.Error(), "GET /v1/thing/{id} and GET /v1/thing/id both generate getThingID") {
		t.Fatalf("want a diagnostic for both colliding patterns, got %v", err)
	}
}
