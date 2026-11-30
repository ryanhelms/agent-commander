package service

import (
	"bufio"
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
	"time"

	"agentcommander/internal/notices"
	"agentcommander/internal/plugins"
	"agentcommander/internal/plugins/releasefixture"
	pluginapi "agentcommander/plugin-api"
)

// noticeFrames reads data frames from GET /v1/notices/events.
func noticeFrames(t *testing.T, ctx context.Context, url string) <-chan notices.Set {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url+"/v1/notices/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("notice stream = %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	frames := make(chan notices.Set, 16)
	go func() {
		defer resp.Body.Close()
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			data, ok := strings.CutPrefix(scanner.Text(), "data: ")
			if !ok {
				continue
			}
			var set notices.Set
			if json.Unmarshal([]byte(data), &set) == nil {
				frames <- set
			}
		}
	}()
	return frames
}

func nextFrame(t *testing.T, frames <-chan notices.Set) notices.Set {
	t.Helper()
	select {
	case set := <-frames:
		return set
	case <-time.After(5 * time.Second):
		t.Fatal("no notice frame within five seconds")
	}
	return notices.Set{}
}

// TestUpdateToAnInstalledPluginRaisesANotice is item 6.1's done criterion:
// an update to an installed fixture plugin raises a notice. It installs
// v1.0.0 through the consent routes against a fake gh, opens the notice
// stream, publishes v1.1.0 and asks for a check. The stream carries the
// update notice, nothing was staged or installed, and no archive was
// downloaded. Staging the update replaces it with a review notice, and
// consent clears it. Opening the stream and reading notices runs no gh.
func TestUpdateToAnInstalledPluginRaisesANotice(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	releasefixture.FakeGH(bin, root)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	key := releasefixture.NewKey()
	publish := func(version string, k releasefixture.Key, network ...string) {
		manifest, _ := json.Marshal(map[string]any{
			"schema": 2, "id": "acme.demo", "version": version, "api": "1", "name": "Demo",
			"capabilities": map[string]any{"network": network},
		})
		releasefixture.Publish(root, releasefixture.Release{
			Repository: "acme/commander-demo", Tag: "v" + version, ID: "acme.demo", Version: version, Key: k,
			Archives: map[string]releasefixture.Archive{plugins.PlatformAny: {
				Name: "demo-" + version + ".tar.gz", Bytes: releasefixture.TarGz([]releasefixture.File{{Name: plugins.ManifestName, Body: string(manifest)}}),
			}},
		})
	}
	dir := t.TempDir()
	api, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api)
	defer server.Close()
	call := func(method, path string, body any, status int) []byte {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(raw)))
		if w.Code != status {
			t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, status)
		}
		return w.Body.Bytes()
	}

	publish("1.0.0", key, "api.example.com")
	var staged plugins.StagedView
	if err := json.Unmarshal(call(http.MethodPost, "/v1/plugins/releases", map[string]string{"repository": "acme/commander-demo"}, http.StatusOK), &staged); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPost, "/v1/plugins/staged/acme.demo/consent",
		map[string]string{"key_fingerprint": staged.Source.PublisherKey.Fingerprint, "digest": staged.Digest}, http.StatusOK)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := len(releasefixture.Calls(root))
	frames := noticeFrames(t, ctx, server.URL)
	if first := nextFrame(t, frames); len(first.Notices) != 0 || len(first.Problems) != 0 {
		t.Fatalf("first frame = %+v", first)
	}
	call(http.MethodGet, "/v1/notices", nil, http.StatusOK)
	call(http.MethodGet, "/v1/plugins/updates", nil, http.StatusOK)
	if got := len(releasefixture.Calls(root)); got != calls {
		t.Fatalf("reading notices ran gh %d times", got-calls)
	}

	publish("1.1.0", key, "api.example.com", "uploads.example.com")
	var checked UpdateList
	if err := json.Unmarshal(call(http.MethodPost, "/v1/plugins/updates/check", nil, http.StatusOK), &checked); err != nil {
		t.Fatal(err)
	}
	if len(checked.Updates) != 1 || checked.Updates[0].Status != plugins.UpdateAvailable {
		t.Fatalf("check = %+v", checked)
	}
	set := nextFrame(t, frames)
	if len(set.Notices) != 1 {
		t.Fatalf("frame after the check = %+v", set)
	}
	notice := set.Notices[0]
	if notice.ID != "plugins.update:acme.demo" || notice.Kind != pluginapi.NoticeKindPluginUpdateAvailable || notice.Source != "plugins" ||
		notice.Tone != pluginapi.ToneFocus || notice.Title != "Demo 1.1.0 is available" || notice.Action == nil ||
		notice.Action.Kind != pluginapi.NoticeActionKindStageRelease || notice.Subject == nil ||
		notice.Subject.Repository != "acme/commander-demo" || notice.Subject.Tag != "v1.1.0" ||
		notice.Subject.InstalledVersion != "1.0.0" || notice.Subject.AvailableVersion != "1.1.0" {
		t.Fatalf("notice = %+v %+v %+v", notice, notice.Subject, notice.Action)
	}
	schema, err := pluginapi.Schema("notice")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(notice)
	var document any
	_ = json.Unmarshal(raw, &document)
	if err := schema.Validate(document); err != nil {
		t.Fatalf("the notice does not match notice.schema.json: %v\n%s", err, raw)
	}
	for _, c := range releasefixture.Calls(root)[calls:] {
		if c[1] == "download" && strings.HasSuffix(c[slices.Index(c, "--pattern")+1], ".tar.gz") {
			t.Fatalf("the check downloaded an archive: %v", c)
		}
	}
	var plugs PluginList
	_ = json.Unmarshal(call(http.MethodGet, "/v1/plugins", nil, http.StatusOK), &plugs)
	var list StagedList
	_ = json.Unmarshal(call(http.MethodGet, "/v1/plugins/staged", nil, http.StatusOK), &list)
	if len(plugs.Plugins) != 1 || plugs.Plugins[0].Version != "1.0.0" || len(list.Staged) != 0 {
		t.Fatalf("a check must not stage or install: %+v, %+v", plugs.Plugins, list.Staged)
	}

	// The notice's action: stage the named release. The update notice gives
	// way to the review notice, because the update adds a capability.
	call(http.MethodPost, "/v1/plugins/releases", map[string]string{"repository": notice.Subject.Repository, "tag": notice.Subject.Tag}, http.StatusOK)
	set = nextFrame(t, frames)
	if len(set.Notices) != 1 || set.Notices[0].Kind != pluginapi.NoticeKindPluginReleaseStaged ||
		set.Notices[0].Action.Kind != pluginapi.NoticeActionKindReviewStaged {
		t.Fatalf("frame after staging = %+v", set)
	}
	if err := json.Unmarshal(call(http.MethodGet, "/v1/plugins/staged", nil, http.StatusOK), &list); err != nil || len(list.Staged) != 1 {
		t.Fatalf("staged = %+v, %v", list, err)
	}
	call(http.MethodPost, "/v1/plugins/staged/acme.demo/consent",
		map[string]string{"key_fingerprint": list.Staged[0].Source.PublisherKey.Fingerprint, "digest": list.Staged[0].Digest}, http.StatusOK)
	if set = nextFrame(t, frames); len(set.Notices) != 0 {
		t.Fatalf("frame after consent = %+v", set)
	}

	// A newest release signed by another key raises a failure notice.
	publish("2.0.0", releasefixture.NewKey(), "api.example.com")
	call(http.MethodPost, "/v1/plugins/updates/check", map[string]string{"id": "acme.demo"}, http.StatusOK)
	set = nextFrame(t, frames)
	if len(set.Notices) != 1 || set.Notices[0].Kind != pluginapi.NoticeKindPluginUpdateRefused ||
		set.Notices[0].Tone != pluginapi.ToneFailure || set.Notices[0].Action != nil {
		t.Fatalf("frame after a key change = %+v", set)
	}
	call(http.MethodPost, "/v1/plugins/updates/check", map[string]string{"id": "acme.missing"}, http.StatusNotFound)
	call(http.MethodPost, "/v1/plugins/updates/check", map[string]string{"plugin": "acme.demo"}, http.StatusBadRequest)
}

// TestNoticeBusCarriesCatalogNoticesAndOtherProcessChanges checks that the
// bus keeps the catalog notices the old route sends, that a change written
// by another process reaches an open stream, and that an unreadable source
// is a problem while the others still appear.
func TestNoticeBusCarriesCatalogNoticesAndOtherProcessChanges(t *testing.T) {
	f := newFixture(t)
	worker := f.run()
	f.call(http.MethodGet, "/v1/notices/events", worker.Token, nil, http.StatusForbidden, "")
	f.call(http.MethodGet, "/v1/notices", worker.Token, nil, http.StatusForbidden, "")

	var set notices.Set
	if err := json.Unmarshal(f.call(http.MethodGet, "/v1/notices", "", nil, http.StatusOK, ""), &set); err != nil ||
		len(set.Notices) != 0 || len(set.Problems) != 0 {
		t.Fatalf("empty state = %+v, %v", set, err)
	}

	pins := filepath.Join(f.dir, "catalog", "pins")
	if err := os.MkdirAll(pins, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pins, "broken.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := f.call(http.MethodGet, "/v1/notices", "", nil, http.StatusOK, "")
	if strings.Contains(string(body), f.dir) {
		t.Fatalf("a problem must not name local paths: %s", body)
	}
	if err := json.Unmarshal(body, &set); err != nil ||
		len(set.Problems) != 1 || set.Problems[0].Source != notices.SourceCatalog {
		t.Fatalf("an unreadable catalog must be a problem, not a failure: %+v, %v", set, err)
	}
	if err := os.Remove(filepath.Join(pins, "broken.json")); err != nil {
		t.Fatal(err)
	}

	// Another process, such as agentctl, changes a watched file; an open
	// stream reads it within the poll, with no bus wake.
	server := httptest.NewServer(f.api)
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	frames := noticeFrames(t, ctx, server.URL)
	if first := nextFrame(t, frames); len(first.Notices) != 0 {
		t.Fatalf("first frame = %+v", first)
	}
	if err := os.MkdirAll(plugins.Root(f.dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pins, "broken.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if set := nextFrame(t, frames); len(set.Problems) != 1 {
		t.Fatalf("a change made outside the service must reach the stream: %+v", set)
	}
}
