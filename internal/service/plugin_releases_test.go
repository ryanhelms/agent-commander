package service

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"agentcommander/internal/plugins"
	"agentcommander/internal/plugins/releasefixture"
)

// TestReleaseConsentRoutes drives the routes the install consent sheet uses
// against a fake gh: stage, list, consent, an update with a new capability
// that stays staged, discard and rollback.
func TestReleaseConsentRoutes(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	releasefixture.FakeGH(bin, root)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	key := releasefixture.NewKey()
	publish := func(version string, network ...string) {
		manifest, _ := json.Marshal(map[string]any{
			"schema": 2, "id": "acme.demo", "version": version, "api": "1", "name": "Demo",
			"capabilities": map[string]any{"network": network},
		})
		releasefixture.Publish(root, releasefixture.Release{
			Repository: "acme/commander-demo", Tag: "v" + version, ID: "acme.demo", Version: version, Key: key,
			Archives: map[string]releasefixture.Archive{plugins.PlatformAny: {
				Name: "demo.tar.gz", Bytes: releasefixture.TarGz([]releasefixture.File{{Name: plugins.ManifestName, Body: string(manifest)}}),
			}},
		})
	}
	dir := t.TempDir()
	api, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any, status int) []byte {
		t.Helper()
		var reader *bytes.Reader
		raw, _ := json.Marshal(body)
		if body == nil {
			raw = nil
		}
		reader = bytes.NewReader(raw)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest(method, path, reader))
		if w.Code != status {
			t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, status)
		}
		return w.Body.Bytes()
	}
	decode := func(raw []byte, v any) {
		t.Helper()
		if err := json.Unmarshal(raw, v); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
	}

	publish("1.0.0", "api.example.com")
	var staged plugins.StagedView
	decode(call(http.MethodPost, "/v1/plugins/releases", map[string]string{"repository": "acme/commander-demo"}, http.StatusOK), &staged)
	if staged.ID != "acme.demo" || staged.KeyStatus != plugins.KeyNew || !staged.ConsentRequired ||
		staged.Source.Repository != "acme/commander-demo" || staged.Source.PublisherKey.Fingerprint != key.Fingerprint ||
		len(staged.NewCapabilities) != 1 {
		t.Fatalf("staged = %+v", staged)
	}
	call(http.MethodPost, "/v1/plugins/releases", map[string]string{"repository": "acme/commander-demo", "tag": "-x"}, http.StatusBadRequest)
	var list StagedList
	decode(call(http.MethodGet, "/v1/plugins/staged", nil, http.StatusOK), &list)
	if len(list.Staged) != 1 || list.Staged[0].Digest != staged.Digest {
		t.Fatalf("staged list = %+v", list)
	}
	var plugs PluginList
	decode(call(http.MethodGet, "/v1/plugins", nil, http.StatusOK), &plugs)
	if len(plugs.Plugins) != 0 {
		t.Fatal("staging must not install")
	}

	consent := map[string]string{"key_fingerprint": key.Fingerprint, "digest": staged.Digest}
	call(http.MethodPost, "/v1/plugins/staged/acme.demo/consent", map[string]string{"key_fingerprint": key.Fingerprint}, http.StatusBadRequest)
	call(http.MethodPost, "/v1/plugins/staged/acme.demo/consent", map[string]string{"key_fingerprint": releasefixture.NewKey().Fingerprint, "digest": staged.Digest}, http.StatusBadRequest)
	call(http.MethodPost, "/v1/plugins/staged/acme.other/consent", consent, http.StatusNotFound)
	decode(call(http.MethodPost, "/v1/plugins/staged/acme.demo/consent", consent, http.StatusOK), &plugs)
	if len(plugs.Plugins) != 1 || plugs.Plugins[0].Version != "1.0.0" || plugs.Plugins[0].Source == nil ||
		plugs.Plugins[0].Source.PublisherKey.Fingerprint != key.Fingerprint || len(plugs.Plugins[0].Consented) != 1 {
		t.Fatalf("plugins after consent = %+v", plugs)
	}
	call(http.MethodPost, "/v1/plugins/acme.demo/rollback", nil, http.StatusConflict)

	publish("2.0.0", "api.example.com", "uploads.example.com")
	decode(call(http.MethodPost, "/v1/plugins/releases", map[string]string{"repository": "acme/commander-demo", "tag": "v2.0.0"}, http.StatusOK), &staged)
	if staged.KeyStatus != plugins.KeyPinned || !staged.ConsentRequired || staged.InstalledVersion != "1.0.0" ||
		len(staged.NewCapabilities) != 1 || staged.NewCapabilities[0].Value != "uploads.example.com" {
		t.Fatalf("update = %+v", staged)
	}
	decode(call(http.MethodGet, "/v1/plugins", nil, http.StatusOK), &plugs)
	if plugs.Plugins[0].Version != "1.0.0" {
		t.Fatal("an update with a new capability must stay staged")
	}
	consent["digest"] = staged.Digest
	decode(call(http.MethodPost, "/v1/plugins/staged/acme.demo/consent", consent, http.StatusOK), &plugs)
	if plugs.Plugins[0].Version != "2.0.0" || plugs.Plugins[0].PreviousVersion != "1.0.0" {
		t.Fatalf("after update consent = %+v", plugs.Plugins[0])
	}
	decode(call(http.MethodPost, "/v1/plugins/acme.demo/rollback", nil, http.StatusOK), &plugs)
	if plugs.Plugins[0].Version != "1.0.0" || plugs.Plugins[0].PreviousVersion != "2.0.0" || plugs.Plugins[0].State != plugins.StateEnabled {
		t.Fatalf("after rollback = %+v", plugs.Plugins[0])
	}
	call(http.MethodPost, "/v1/plugins/acme.missing/rollback", nil, http.StatusNotFound)

	publish("3.0.0", "more.example.com")
	call(http.MethodPost, "/v1/plugins/releases", map[string]string{"repository": "acme/commander-demo"}, http.StatusOK)
	decode(call(http.MethodPost, "/v1/plugins/staged/acme.demo/discard", nil, http.StatusOK), &list)
	if len(list.Staged) != 0 {
		t.Fatalf("after discard = %+v", list)
	}
	call(http.MethodPost, "/v1/plugins/staged/acme.demo/discard", nil, http.StatusNotFound)

	// A changed key is refused and stages nothing.
	key = releasefixture.NewKey()
	publish("4.0.0", "api.example.com")
	if body := call(http.MethodPost, "/v1/plugins/releases", map[string]string{"repository": "acme/commander-demo"}, http.StatusBadRequest); !strings.Contains(string(body), "changed") {
		t.Fatalf("changed key: %s", body)
	}
	decode(call(http.MethodGet, "/v1/plugins/staged", nil, http.StatusOK), &list)
	if len(list.Staged) != 0 {
		t.Fatalf("a changed key must stage nothing: %+v", list)
	}
}
