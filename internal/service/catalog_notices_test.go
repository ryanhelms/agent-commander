package service

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentcommander/internal/catalog"
	"agentcommander/internal/notices"
	pluginapi "agentcommander/plugin-api"
)

func TestCatalogNoticeStreamRequiresOwnerAndReadablePins(t *testing.T) {
	f := newFixture(t)
	const path = "/v1/catalog/notices/events"
	worker := f.run()
	f.call(http.MethodGet, path, worker.Token, nil, http.StatusForbidden, "")
	dir := filepath.Join(f.dir, "catalog", "pins")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	body := f.call(http.MethodGet, path, "", nil, http.StatusServiceUnavailable, "")
	if !strings.Contains(string(body), "catalog notices are unavailable") || strings.Contains(string(body), f.dir) {
		t.Fatalf("unexpected initial read failure: %s", body)
	}
}

// TestCatalogNoticesJoinTheBus writes an adapter pin carrying a verified
// update, as a catalog refresh leaves it, and checks the bus carries the
// same update the old catalog route reports, in the notice schema.
func TestCatalogNoticesJoinTheBus(t *testing.T) {
	state := t.TempDir()
	pins := filepath.Join(state, "catalog", "pins")
	if err := os.MkdirAll(pins, 0o700); err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("ab", 32)
	pin := `{"current":{"id":"demo-acp","version":"1.0.0","manifest_sha256":"` + digest + `","command":"/bin/true"},"releases":{},
		"verified_update_notice":{"adapterId":"demo-acp","currentVersion":"1.0.0","availableVersion":"1.1.0","manifestSHA256":"` + digest + `"}}`
	if err := os.WriteFile(filepath.Join(pins, "demo-acp.json"), []byte(pin), 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := catalog.RefreshNotices(state)
	if err != nil || len(old) != 1 {
		t.Fatalf("catalog notices = %+v, %v", old, err)
	}
	reader := notices.Reader{catalogNoticeSource(), notices.PluginSource()}
	set := reader.Read(state)
	if len(set.Problems) != 0 || len(set.Notices) != 1 {
		t.Fatalf("set = %+v", set)
	}
	n := set.Notices[0]
	if n.ID != "catalog.adapter:demo-acp" || n.Kind != pluginapi.NoticeKindAdapterUpdateStaged || n.Source != catalogNoticeName ||
		n.Action != nil || n.Subject.Adapter != old[0].AdapterID || n.Subject.AvailableVersion != old[0].AvailableVersion ||
		n.Subject.InstalledVersion != old[0].CurrentVersion || n.Subject.Digest != old[0].ManifestSHA256 {
		t.Fatalf("notice = %+v %+v", n, n.Subject)
	}
	schema, err := pluginapi.Schema("notice")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(n)
	var document any
	_ = json.Unmarshal(raw, &document)
	if err := schema.Validate(document); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if reader.Stamp(state) != reader.Stamp(state) {
		t.Fatal("the stamp must be stable while nothing changes")
	}
}
