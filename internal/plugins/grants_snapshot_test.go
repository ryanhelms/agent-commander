package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestGrantSnapshotMatchesFileBackedOperations(t *testing.T) {
	state, project, other := t.TempDir(), t.TempDir(), t.TempDir()
	records := []Record{{ID: "acme.plugin", Version: "1", SettingsSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"site":{"type":"string"}}}`), Tools: []ToolRecord{{ID: "acme.plugin.read", Version: 1}, {ID: "acme.plugin.other", Version: 2}}}}
	if err := saveInstalled(state, records); err != nil {
		t.Fatal(err)
	}
	initial := []byte(fmt.Sprintf(`{"projects":[{"path":%q,"tools":{"legacy.compiled":1,"missing.tool":{"version":3,"settings":{"x":4}}}},{"path":%q,"tools":{"acme.plugin.other":2}}]}`, project, other))
	path := filepath.Join(state, grantsName)
	if err := os.WriteFile(path, initial, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, tool, project string
		version             int
		settings            json.RawMessage
		valid               bool
	}{
		{"valid settings", "acme.plugin.read", project, 1, json.RawMessage(`{"site":"lab"}`), true},
		{"unavailable tool", "acme.plugin.missing", project, 1, nil, false},
		{"wrong version", "acme.plugin.read", project, 2, nil, false},
		{"invalid settings", "acme.plugin.read", project, 1, json.RawMessage(`{"other":true}`), false},
		{"relative path", "acme.plugin.read", "relative", 1, nil, false},
		{"missing project", "acme.plugin.read", filepath.Join(project, "missing"), 1, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, initial, 0600); err != nil {
				t.Fatal(err)
			}
			out, snapshotErr := GrantSnapshot(initial, records, tc.tool, tc.version, tc.project, tc.settings)
			fileErr := Grant(state, tc.tool, tc.version, tc.project, tc.settings)
			if (snapshotErr == nil) != tc.valid || (fileErr == nil) != tc.valid {
				t.Fatalf("snapshot %v, file %v", snapshotErr, fileErr)
			}
			if !tc.valid {
				if snapshotErr.Error() != fileErr.Error() {
					t.Fatalf("error mismatch: %v versus %v", snapshotErr, fileErr)
				}
				return
			}
			written, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(out, written) {
				t.Fatalf("snapshot differs from file: %v\n%s\n%s", err, out, written)
			}
			list, err := GrantsSnapshot(out)
			fileList, fileErr := Grants(state)
			if err != nil || fileErr != nil || !reflect.DeepEqual(list, fileList) {
				t.Fatalf("list mismatch: %v %v", err, fileErr)
			}
			if !bytes.Contains(out, []byte(`"missing.tool"`)) || !bytes.Contains(out, []byte(`"legacy.compiled"`)) {
				t.Fatal("unavailable or compiled tool lost")
			}
		})
	}
}

func TestRevokeSnapshotMatchesRemovalAndNoOp(t *testing.T) {
	state, project, other := t.TempDir(), t.TempDir(), t.TempDir()
	initial := []byte(fmt.Sprintf(`{"projects":[{"path":%q,"tools":{"acme.plugin.read":1,"missing.tool":3}},{"path":%q,"tools":{"acme.plugin.read":1,"acme.plugin.other":2}}]}`, project, other))
	path := filepath.Join(state, grantsName)
	for _, tc := range []struct {
		name, project string
		ids           []string
		changed       bool
	}{
		{"one project", project, []string{"acme.plugin.read"}, true},
		{"plugin removal", "", []string{"acme.plugin.read", "acme.plugin.other"}, true},
		{"no matching grant", project, []string{"absent.tool"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, initial, 0600); err != nil {
				t.Fatal(err)
			}
			out, changed, err := RevokeSnapshot(initial, tc.project, tc.ids)
			if err != nil || changed != tc.changed {
				t.Fatalf("snapshot: changed %v, %v", changed, err)
			}
			if err := revokeTools(state, tc.project, tc.ids); err != nil {
				t.Fatal(err)
			}
			written, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(out, written) {
				t.Fatalf("snapshot differs from file: %v\n%s\n%s", err, out, written)
			}
			if !bytes.Contains(out, []byte(`"missing.tool"`)) {
				t.Fatal("unrelated unavailable tool lost")
			}
		})
	}
}

func TestSnapshotRequiresExplicitGrantDocument(t *testing.T) {
	for _, raw := range [][]byte{nil, []byte(`{}`), bytes.Repeat([]byte("x"), 64<<10+1)} {
		if _, err := GrantsSnapshot(raw); err == nil {
			t.Fatal("accepted invalid listing")
		}
		if _, _, err := RevokeSnapshot(raw, "", nil); err == nil {
			t.Fatal("accepted invalid mutation")
		}
	}
}

func TestGrantSnapshotRejectsNullToolMapWithoutMutation(t *testing.T) {
	state, project := t.TempDir(), t.TempDir()
	records := []Record{{ID: "acme.plugin", Tools: []ToolRecord{{ID: "acme.plugin.read", Version: 1}}}}
	if err := saveInstalled(state, records); err != nil {
		t.Fatal(err)
	}
	raw := []byte(fmt.Sprintf(`{"projects":[{"path":%q,"tools":null}]}`, project))
	path := filepath.Join(state, grantsName)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantSnapshot(raw, records, "acme.plugin.read", 1, project, nil); err == nil {
		t.Fatal("snapshot accepted a null tool map")
	}
	if err := Grant(state, "acme.plugin.read", 1, project, nil); err == nil {
		t.Fatal("file-backed grant accepted a null tool map")
	}
	if written, err := os.ReadFile(path); err != nil || !bytes.Equal(written, raw) {
		t.Fatalf("bad input changed: %v", err)
	}
}
