package toolregistry

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSnapshotAndLegacyGrantLoadingAgree(t *testing.T) {
	project := t.TempDir()
	state := t.TempDir()
	configured := fixtureTool()
	configured.Descriptor.ID = "fixture.configured"
	handler := configured.Run
	configured.Run = nil
	configured.Bind = func(settings json.RawMessage) (Handler, error) {
		if string(settings) != `{"mode":"safe"}` {
			return nil, fmt.Errorf("unexpected settings")
		}
		return handler, nil
	}
	tools := []Tool{fixtureTool(), configured}
	for _, test := range []struct {
		name  string
		body  string
		valid bool
	}{
		{"mixed grants", fmt.Sprintf(`{"projects":[{"path":%q,"tools":{"fixture.read":1,"fixture.configured":{"version":1,"settings":{"mode":"safe"}},"fixture.unavailable":3}}]}`, project), true},
		{"empty", `{"projects":[]}`, true},
		{"missing array", `{}`, false},
		{"trailing document", `{"projects":[]} {}`, false},
		{"unknown top field", `{"projects":[],"extra":true}`, false},
		{"missing registration malformed", fmt.Sprintf(`{"projects":[{"path":%q,"tools":{"fixture.unavailable":0}}]}`, project), false},
		{"duplicate project", fmt.Sprintf(`{"projects":[{"path":%q,"tools":{"fixture.read":1}},{"path":%q,"tools":{"fixture.read":1}}]}`, project, project), false},
		{"too large", `{"projects":[]}` + strings.Repeat(" ", 64<<10), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(state, "tool-grants.json"), []byte(test.body), 0600); err != nil {
				t.Fatal(err)
			}
			legacy, legacyErr := Load(state, tools...)
			snapshot, snapshotErr := LoadSnapshot([]byte(test.body), tools...)
			if (legacyErr == nil) != test.valid || (snapshotErr == nil) != test.valid {
				t.Fatalf("legacy error %v; snapshot error %v", legacyErr, snapshotErr)
			}
			if !test.valid {
				return
			}
			if !reflect.DeepEqual(legacy.Grants(), snapshot.Grants()) || !reflect.DeepEqual(legacy.UnavailableGrants(), snapshot.UnavailableGrants()) || !reflect.DeepEqual(legacy.Project(project).Descriptors(), snapshot.Project(project).Descriptors()) {
				t.Fatal("snapshot binding differs from existing file binding")
			}
		})
	}
}

func TestSnapshotRequiresExplicitEmptyState(t *testing.T) {
	for _, raw := range [][]byte{nil, []byte(""), []byte("null")} {
		if _, err := LoadSnapshot(raw, fixtureTool()); err == nil {
			t.Fatal("missing snapshot treated as an empty store")
		}
	}
	registry, err := LoadSnapshot([]byte(`{"projects":[]}`), fixtureTool())
	if err != nil || len(registry.Grants()) != 0 {
		t.Fatalf("explicit empty snapshot: %v", err)
	}
}
