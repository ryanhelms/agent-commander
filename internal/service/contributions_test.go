package service

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/contributions"
	pluginapi "agentcommander/plugin-api"
)

func decodeSnapshot(t *testing.T, raw []byte) pluginapi.ContributionSnapshot {
	t.Helper()
	var s pluginapi.ContributionSnapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return s
}

// testPluginRoutes serves the Plugins routes over a binding of the files as
// they are now, without a service.
func testPluginRoutes(t *testing.T, dir string) *pluginRoutes {
	t.Helper()
	binding, err := newToolBinding(dir, ToolSource{})
	if err != nil {
		t.Fatal(err)
	}
	return newPluginRoutes(dir, binding, binding.refresh)
}

func TestContributionRoutesServeOnlyTheOwner(t *testing.T) {
	f := newFixture(t)
	worker := f.run()
	for _, path := range []string{"/v1/plugins/contributions", "/v1/plugins/contributions/events"} {
		f.call(http.MethodGet, path, worker.Token, nil, http.StatusForbidden, "")
	}
	// The plugin log route next to them still resolves to its own handler.
	f.call(http.MethodGet, "/v1/plugins/acme.mqtt/log", "", nil, http.StatusNotFound, "")
}

func TestContributionsFilledFromInstalledPlugins(t *testing.T) {
	f := newFixture(t)
	if s := decodeSnapshot(t, f.call(http.MethodGet, "/v1/plugins/contributions", "", nil, http.StatusOK, "")); len(s.Contributions) != 0 || s.Revision != 0 {
		t.Fatalf("nothing installed: %+v", s)
	}
	dir := t.TempDir()
	installFakePlugin(t, dir)
	api, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	api.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/plugins/contributions", nil))
	schema, err := pluginapi.Schema("contribution-snapshot")
	if err != nil {
		t.Fatal(err)
	}
	var document any
	if err := json.Unmarshal(w.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(document); err != nil {
		t.Fatalf("the snapshot does not match its contract schema: %v", err)
	}
	s := decodeSnapshot(t, w.Body.Bytes())
	if len(s.Contributions) != 2 || s.Revision != 1 {
		t.Fatalf("snapshot %s", w.Body.Bytes())
	}
	for i, id := range []string{"acme.mqtt.list_topics", "acme.mqtt.read_messages"} {
		c := s.Contributions[i]
		var tool pluginapi.Tool
		if err := json.Unmarshal(c.Value, &tool); err != nil || c.Point != "tools" || c.Owner != "acme.mqtt" || c.OwnerVersion != "1.0.0" || c.System || tool.ID != id {
			t.Fatalf("entry %d: %+v (%v)", i, c, err)
		}
	}
}

func TestTamperedPluginContributesNothing(t *testing.T) {
	dir := t.TempDir()
	record := installFakePlugin(t, dir)
	if err := os.WriteFile(filepath.Join(record.Dir(dir), "bin", "server"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if s := testPluginRoutes(t, dir).contributions.Snapshot(); len(s.Contributions) != 0 {
		t.Fatalf("a tampered plugin contributed %+v", s)
	}
}

// The plan's acceptance check for item 1.1: a connected stream sees a
// contribution added and then removed while the service runs.
func TestContributionStreamSeesAddAndRemove(t *testing.T) {
	routes := testPluginRoutes(t, t.TempDir())
	mux := newRouteMux()
	routes.register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/plugins/contributions/events", nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %d %s", response.StatusCode, response.Header.Get("Content-Type"))
	}
	frames := bufio.NewScanner(response.Body)
	next := func() pluginapi.ContributionSnapshot {
		t.Helper()
		for frames.Scan() {
			if data, ok := strings.CutPrefix(frames.Text(), "data: "); ok {
				return decodeSnapshot(t, []byte(data))
			}
		}
		t.Fatalf("stream ended: %v", frames.Err())
		return pluginapi.ContributionSnapshot{}
	}

	if first := next(); first.Revision != 0 || len(first.Contributions) != 0 {
		t.Fatalf("first frame %+v", first)
	}
	owner := contributions.Owner{ID: "acme.dusk", Version: "1.0.0"}
	theme := json.RawMessage(`{"id":"acme.dusk.theme","title":"Dusk","file":"themes/dusk.json"}`)
	if _, err := routes.contributions.Put(owner, map[string][]json.RawMessage{"themes": {theme}}); err != nil {
		t.Fatal(err)
	}
	added := next()
	if added.Revision != 1 || len(added.Contributions) != 1 {
		t.Fatalf("after add %+v", added)
	}
	if c := added.Contributions[0]; c.Point != "themes" || c.Owner != owner.ID || c.OwnerVersion != owner.Version || string(c.Value) != string(theme) {
		t.Fatalf("added entry %+v", c)
	}
	if _, removed := routes.contributions.Remove(owner.ID); !removed {
		t.Fatal("remove found nothing")
	}
	if gone := next(); gone.Revision != 2 || len(gone.Contributions) != 0 {
		t.Fatalf("after remove %+v", gone)
	}
}
