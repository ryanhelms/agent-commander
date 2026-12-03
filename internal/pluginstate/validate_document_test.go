package pluginstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The read-only validator preserves the legacy decoder's behavior. A caller
// moving security state must apply its own bounded, strict input checks first.
func TestValidateDocumentRetainsLegacyEnvelopeDecoding(t *testing.T) {
	for name, raw := range map[string]string{
		"case alias":     `{"format":1,"plugin":"wrong","PLUGIN":"commander.example","section":"commander.example.notes","version":1,"value":{"notes":[]}}`,
		"large envelope": `{"format":1,"plugin":"commander.example","section":"commander.example.notes","version":1,"value":{"notes":[]},"unknown":"` + strings.Repeat("x", MaxValueBytes+1) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			h, err := Open(dir).Register("commander.example", notes(1, "device"))
			if err != nil {
				t.Fatal(err)
			}
			value, version, err := h.ValidateDocument("", []byte(raw))
			if err != nil || version != 1 {
				t.Fatalf("legacy envelope rejected: version %d, %v", version, err)
			}
			if err := os.MkdirAll(filepath.Dir(h.path("")), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(h.path(""), []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := h.Get("")
			if err != nil || !bytes.Equal(got, value) {
				t.Fatalf("validation and Get differ: %v", err)
			}
		})
	}
}

func TestValidateDocumentMatchesUncachedGet(t *testing.T) {
	const prefix = `{"format":1,"plugin":"commander.example","section":"commander.example.notes","version":`
	cases := []struct {
		name string
		raw  string
	}{
		{"valid", prefix + `1,"value":{"notes":["a"]}}`},
		{"wrong format", `{"format":2,"plugin":"commander.example","section":"commander.example.notes","version":1,"value":{"notes":[]}}`},
		{"wrong plugin", `{"format":1,"plugin":"commander.other","section":"commander.example.notes","version":1,"value":{"notes":[]}}`},
		{"wrong section", `{"format":1,"plugin":"commander.example","section":"commander.other.notes","version":1,"value":{"notes":[]}}`},
		{"wrong project", prefix + `1,"project":"p","value":{"notes":[]}}`},
		{"newer", prefix + `2,"value":{"notes":[]}}`},
		{"older", prefix + `0,"value":{"notes":[]}}`},
		{"invalid schema", prefix + `1,"value":{"notes":[1]}}`},
		{"invalid JSON", prefix + `1,"value":`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			h, err := Open(dir).Register("commander.example", notes(1, "device"))
			if err != nil {
				t.Fatal(err)
			}
			raw := []byte(tc.raw)
			original := bytes.Clone(raw)
			value, version, validationErr := h.ValidateDocument("", raw)
			if !bytes.Equal(raw, original) {
				t.Fatal("validation changed its input")
			}
			if _, err := os.Stat(filepath.Join(dir, "commander.example")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("validation touched the store: %v", err)
			}
			path := h.path("")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			got, getErr := h.Get("")
			if (validationErr == nil) != (getErr == nil) || validationErr != nil && validationErr.Error() != getErr.Error() {
				t.Fatalf("validation = %v; Get = %v", validationErr, getErr)
			}
			if validationErr == nil && (version != 1 || !bytes.Equal(value, got)) {
				t.Fatal("validation and Get differ")
			}
		})
	}
}

func TestValidateDocumentKeepsCacheAndDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	h, err := Open(dir).Register("commander.example", notes(1, "device"))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Set("", json.RawMessage(`{"notes":["original"]}`)); err != nil {
		t.Fatal(err)
	}
	path := h.path("")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"format":1,"plugin":"commander.example","section":"commander.example.notes","version":1,"value":{"notes":["other"]}}`)
	value, _, err := h.ValidateDocument("", raw)
	if err != nil {
		t.Fatal(err)
	}
	value[0] = 'x'
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("validation changed the file")
	}
	got, err := h.Get("")
	if err != nil || string(got) != `{"notes":["original"]}` {
		t.Fatalf("validation changed cache: %s, %v", got, err)
	}
	if err := h.Update("", func(current json.RawMessage) (json.RawMessage, error) {
		if string(current) != `{"notes":["original"]}` {
			t.Fatal("update observed validated data")
		}
		return json.RawMessage(`{"notes":["updated"]}`), nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err = h.Get("")
	if err != nil || string(got) != `{"notes":["updated"]}` {
		t.Fatalf("update changed behavior: %s, %v", got, err)
	}
}

func TestValidateDocumentUsesDeclaredMigration(t *testing.T) {
	dir := t.TempDir()
	path := writeVersion(t, dir, 1, `{"text":"first"}`)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decl := notes(2, "device")
	decl.MigratesFrom = []int{1}
	decl.Migrations = map[int]Migration{1: func(v json.RawMessage) (json.RawMessage, error) {
		var prior struct{ Text string }
		if err := json.Unmarshal(v, &prior); err != nil {
			return nil, err
		}
		return json.Marshal(map[string][]string{"notes": {prior.Text}})
	}}
	h, err := Open(dir).Register("commander.example", decl)
	if err != nil {
		t.Fatal(err)
	}
	value, version, err := h.ValidateDocument("", raw)
	if err != nil || version != 1 || string(value) != `{"notes":["first"]}` {
		t.Fatalf("migration validation = %s, %d, %v", value, version, err)
	}
	got, err := h.Get("")
	if err != nil || !bytes.Equal(got, value) {
		t.Fatalf("migration Get = %s, %v", got, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, raw) {
		t.Fatal("validation or Get rewrote migrated source")
	}
	if _, err := os.Stat(path + ".v1.bak"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("validation wrote backup: %v", err)
	}
	if err := h.Update("", func(v json.RawMessage) (json.RawMessage, error) { return v, nil }); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(path + ".v1.bak")
	if err != nil || !bytes.Equal(backup, raw) {
		t.Fatal("migration update did not retain original")
	}
}

func TestValidateDocumentChecksProjectScope(t *testing.T) {
	h, err := Open(t.TempDir()).Register("commander.example", notes(1, "project"))
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"format":1,"plugin":"commander.example","section":"commander.example.notes","version":1,"project":"p","value":{"notes":[]}}`)
	if _, _, err := h.ValidateDocument("", raw); err == nil {
		t.Fatal("accepted omitted project")
	}
	if _, _, err := h.ValidateDocument("q", raw); err == nil {
		t.Fatal("accepted mismatched project")
	}
	if _, _, err := h.ValidateDocument("p", raw); err != nil {
		t.Fatal(err)
	}
}
