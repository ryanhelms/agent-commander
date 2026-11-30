package notices

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentcommander/internal/catalog"
	pluginapi "agentcommander/plugin-api"
)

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
	set := Read(state)
	if len(set.Problems) != 0 || len(set.Notices) != 1 {
		t.Fatalf("set = %+v", set)
	}
	n := set.Notices[0]
	if n.ID != "catalog.adapter:demo-acp" || n.Kind != pluginapi.NoticeKindAdapterUpdateStaged || n.Source != SourceCatalog ||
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
	if Stamp(state) != Stamp(state) {
		t.Fatal("the stamp must be stable while nothing changes")
	}
}

func TestClipKeepsWholeCharacters(t *testing.T) {
	long := strings.Repeat("é", 100)
	clipped := clip(long, 128)
	if len(clipped) > 128 || !strings.HasSuffix(clipped, "…") || !json.Valid([]byte(`"`+clipped+`"`)) {
		t.Fatalf("clip = %q (%d bytes)", clipped, len(clipped))
	}
	if clip("short", 128) != "short" {
		t.Fatal("short text must not change")
	}
}
