package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentcommander/internal/plugins"
)

const (
	panelPlugin = "fixture.panel"
	panelPage   = "fixture.panel.lines"
	panelFiles  = "/v1/plugins/" + panelPlugin + "/pages/" + panelPage + "/files/"
	panelPress  = "/v1/plugins/" + panelPlugin + "/pages/" + panelPage + "/commands"
)

// installPanelPlugin installs a plugin with a web panel, a declarative page
// and two commands, with this test binary as its process, and returns a
// service bound to it. With panelOnly the plugin has the panel and its
// commands and no declarative page, so its process has no page hub.
func installPanelPlugin(t *testing.T, panelOnly ...bool) *fixture {
	t.Helper()
	dir, pkg := t.TempDir(), t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"bin/server":       program,
		"panel/index.html": []byte("<!doctype html><title>Lines</title>"),
		"panel/js/app.js":  []byte("window.agentCommander.ready();"),
		"panel/exact.bin":  bytes.Repeat([]byte("x"), plugins.MaxPanelFileBytes),
		"panel/large.bin":  bytes.Repeat([]byte("x"), plugins.MaxPanelFileBytes+1),
	}
	for name, data := range files {
		if err := os.MkdirAll(filepath.Join(pkg, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkg, name), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	manifest := map[string]any{
		"schema": 2, "id": panelPlugin, "version": "1.0.0", "api": "1", "name": "Panel",
		"runtime":      map[string]any{"command": []string{"bin/server"}, "env_allow": []string{pageFixtureMode}},
		"capabilities": map[string]any{"ui": []string{"page", "panel"}},
		"contributes": map[string]any{
			"pages": []any{
				map[string]any{"id": panelPage, "title": "Lines", "kind": "panel", "entry": "panel/index.html"},
				map[string]any{"id": panelPlugin + ".broker", "title": "Broker", "kind": "declarative",
					"sources": []string{panelPlugin + ".messages", panelPlugin + ".figures"}},
			},
			"commands": []any{
				map[string]any{"id": panelPlugin + ".status", "title": "Status"},
				map[string]any{"id": panelPlugin + ".show", "title": "Show", "opens": panelPlugin + ".place"},
			},
		},
	}
	if len(panelOnly) > 0 && panelOnly[0] {
		contributes := manifest["contributes"].(map[string]any)
		contributes["pages"] = contributes["pages"].([]any)[:1]
		manifest["capabilities"] = map[string]any{"ui": []string{"panel"}}
	}
	raw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(pkg, plugins.ManifestName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(pageFixtureMode, "pages")
	if _, err := plugins.Install(context.Background(), dir, pkg, plugins.InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	host := plugins.NewHost(dir)
	t.Cleanup(host.Close)
	f := &fixture{t: t, dir: dir, p: recorder{make(chan LaunchSpec, 10), make(chan string, 10)}}
	if f.api, err = NewWithTools(dir, f.p, ToolSource{Plugins: host}); err != nil {
		t.Fatal(err)
	}
	return f
}

// get sends a GET with the escaped path as given and returns the recorder.
func (f *fixture) get(escaped string, header http.Header) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(http.MethodGet, escaped, nil)
	for k, v := range header {
		r.Header[k] = v
	}
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	return w
}

func TestPanelFilesServeThePackageToTheOwnerOnly(t *testing.T) {
	f := installPanelPlugin(t)

	for path, want := range map[string]string{
		"panel/index.html":  "<!doctype html><title>Lines</title>",
		"panel/js/app.js":   "window.agentCommander.ready();",
		"panel/%6As/app.js": "window.agentCommander.ready();", // an escaped letter
	} {
		w := f.get(panelFiles+path, nil)
		if w.Code != http.StatusOK || w.Body.String() != want || w.Header().Get("Content-Type") != "application/octet-stream" {
			t.Fatalf("GET %s: %d %q %v", path, w.Code, w.Body.String(), w.Header())
		}
	}
	if w := f.get(panelFiles+"panel/exact.bin", nil); w.Code != http.StatusOK || w.Body.Len() != plugins.MaxPanelFileBytes {
		t.Fatalf("a file of exactly 4 MiB: %d, %d bytes", w.Code, w.Body.Len())
	}

	// Every file that cannot be served is 404, whatever the reason.
	for name, path := range map[string]string{
		"a missing file":            "panel/missing.html",
		"a directory":               "panel",
		"a file over 4 MiB":         "panel/large.bin",
		"an escaped dot-dot":        "panel/%2e%2e/%2e%2e/" + plugins.ManifestName,
		"an escaped dot":            "%2e/panel/index.html",
		"an escaped slash":          "panel%2Findex.html",
		"an escaped backslash":      "panel%5Cindex.html",
		"an escaped NUL":            "panel/index.html%00",
		"a trailing slash":          "panel/",
		"a path over 1 KiB":         strings.Repeat("a/", 600) + "x",
		"no path":                   "",
		"the version's parent":      "%2e%2e/" + panelPlugin + "/1.0.0/panel/index.html",
		"the installed.json beside": "%2e%2e/%2e%2e/installed.json",
	} {
		if w := f.get(panelFiles+path, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s (%s): %d %s", name, path, w.Code, w.Body.String())
		}
	}

	// The page must be a panel of a bound plugin.
	for path, code := range map[string]int{
		"/v1/plugins/" + panelPlugin + "/pages/" + panelPlugin + ".broker/files/panel/index.html": http.StatusNotFound,
		"/v1/plugins/" + panelPlugin + "/pages/" + panelPlugin + ".none/files/panel/index.html":   http.StatusNotFound,
		"/v1/plugins/fixture.other/pages/" + panelPage + "/files/panel/index.html":                http.StatusNotFound,
	} {
		if w := f.get(path, nil); w.Code != code {
			t.Errorf("GET %s: %d, want %d: %s", path, w.Code, code, w.Body.String())
		}
	}

	// Owner only: a bearer, a worker's own token and the device agent are
	// refused before the handler runs.
	worker := f.run()
	for name, header := range map[string]http.Header{
		"a bearer":       {"Authorization": {"Bearer not-a-token"}},
		"a worker token": {"Authorization": {"Bearer " + worker.Token}},
		"the device":     {deviceHeader: {"friend@example"}},
	} {
		if w := f.get(panelFiles+"panel/index.html", header); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", name, w.Code)
		}
		r := httptest.NewRequest(http.MethodPost, panelPress, strings.NewReader(`{"command":"fixture.panel.status"}`))
		for k, v := range header {
			r.Header[k] = v
		}
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s command: %d, want 403", name, w.Code)
		}
	}
	// The routes take the owner class alone, so no plugin-class or hosted
	// request reaches them either.
	found := 0
	for _, route := range Routes(f.api) {
		if route.Pattern != "GET /v1/plugins/{id}/pages/{page}/files/{path...}" && route.Pattern != "POST /v1/plugins/{id}/pages/{page}/commands" {
			continue
		}
		found++
		auth := routeAuth{classes: route.Classes, worker: route.Worker}
		if !slices.Equal(route.Classes, []AuthClass{ClassOwner}) || route.Hosted {
			t.Errorf("%s: classes %v, hosted %v", route.Pattern, route.Classes, route.Hosted)
		}
		if admit(auth, route.Hosted, false, true, false) == nil || admit(auth, route.Hosted, true, false, false) == nil ||
			admit(auth, route.Hosted, false, false, true) == nil {
			t.Errorf("%s admits a hosted client, a bearer or the device", route.Pattern)
		}
	}
	if found != 2 {
		t.Fatalf("found %d panel routes, want 2", found)
	}

	// A disabled plugin serves nothing.
	f.call(http.MethodPost, "/v1/plugins/"+panelPlugin+"/disable", "", nil, http.StatusOK, "")
	if w := f.get(panelFiles+"panel/index.html", nil); w.Code != http.StatusNotFound {
		t.Errorf("a disabled plugin: %d, want 404", w.Code)
	}
}

func TestPanelFilesRefuseAPluginWhoseFilesChanged(t *testing.T) {
	f := installPanelPlugin(t)
	records, err := plugins.List(f.dir)
	if err != nil || len(records) != 1 {
		t.Fatal(records, err)
	}
	if err := os.WriteFile(filepath.Join(records[0].Dir(f.dir), "panel", "index.html"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Disabling and enabling reads installed.json again, as a restart does.
	f.call(http.MethodPost, "/v1/plugins/"+panelPlugin+"/disable", "", nil, http.StatusOK, "")
	f.call(http.MethodPost, "/v1/plugins/"+panelPlugin+"/enable", "", nil, http.StatusOK, "")
	if w := f.get(panelFiles+"panel/index.html", nil); w.Code != http.StatusConflict || strings.Contains(w.Body.String(), "changed") {
		t.Fatalf("a plugin whose files changed: %d %s", w.Code, w.Body.String())
	}
}

func TestPanelCommandsAreThePluginsOwnDeclaredCommands(t *testing.T) {
	f := installPanelPlugin(t)
	press := func(command string, code int) map[string]any {
		t.Helper()
		body := f.call(http.MethodPost, panelPress, "", map[string]any{"command": command}, code, "")
		var answer map[string]any
		_ = json.Unmarshal(body, &answer)
		return answer
	}
	// A declared command without opens reaches the plugin as a page command
	// for the panel.
	answer := press(panelPlugin+".status", http.StatusOK)
	if result, ok := answer["result"].(map[string]any); !ok || result["host_api"] != "1" {
		t.Fatalf("status: %v", answer)
	}
	// Refused: a command the plugin does not declare, one that opens a
	// place, another plugin's command, and a command the declarative page's
	// tree names but the plugin does not declare.
	for _, command := range []string{panelPlugin + ".push", panelPlugin + ".show", "fixture.other.status", panelPlugin + ".select"} {
		if answer := press(command, http.StatusBadRequest); !strings.Contains(answer["error"].(string), "declares no such command") {
			t.Errorf("%s: %v", command, answer)
		}
	}
	// Args must still be an object of at most 16 KiB.
	for _, args := range []string{`[1]`, `"x"`, `{"text":"` + strings.Repeat("x", 16<<10) + `"}`} {
		r := httptest.NewRequest(http.MethodPost, panelPress, strings.NewReader(`{"command":"fixture.panel.status","args":`+args+`}`))
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "JSON object") {
			t.Errorf("args %.20s: %d %s", args, w.Code, w.Body.String())
		}
	}
	// The declarative page keeps its own rule: the tree's commands, and not
	// the panel's.
	broker := "/v1/plugins/" + panelPlugin + "/pages/" + panelPlugin + ".broker/commands"
	f.call(http.MethodPost, broker, "", map[string]any{"command": panelPlugin + ".select", "args": map[string]any{"id": "m1"}}, http.StatusOK, "")
	// The device routes serve declarative pages only. With page sharing on,
	// a friend's device presses the declarative page's command, and the
	// panel's command is refused as a missing page.
	f.call(http.MethodPost, "/v1/plugins/"+panelPlugin+"/sharing", "", map[string]bool{"share_pages": true}, http.StatusOK, "")
	device := func(page, command string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/device/plugins/"+panelPlugin+"/pages/"+page+"/commands",
			strings.NewReader(`{"command":"`+command+`","args":{"id":"m1"}}`))
		r.Header.Set(deviceHeader, "friend@example")
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, r)
		return w
	}
	if w := device(panelPlugin+".broker", panelPlugin+".select"); w.Code != http.StatusOK {
		t.Fatalf("a shared declarative page's command through the device: %d %s", w.Code, w.Body.String())
	}
	if w := device(panelPage, panelPlugin+".status"); w.Code != http.StatusNotFound {
		t.Fatalf("a device pressed a panel's command: %d %s", w.Code, w.Body.String())
	}
}

// A plugin whose only page is a panel keeps a process for its commands,
// with no page hub, and serves its files.
func TestPanelOnlyPluginAnswersItsCommands(t *testing.T) {
	f := installPanelPlugin(t, true)
	body := f.call(http.MethodPost, panelPress, "", map[string]any{"command": panelPlugin + ".status"}, http.StatusOK, "")
	var answer struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || answer.Result["host_api"] != "1" {
		t.Fatalf("status: %s %v", body, err)
	}
	if w := f.get(panelFiles+"panel/index.html", nil); w.Code != http.StatusOK {
		t.Fatalf("files: %d", w.Code)
	}
	f.call(http.MethodPost, panelPress, "", map[string]any{"command": panelPlugin + ".push"}, http.StatusBadRequest, "")
}
