package pluginstate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	pluginapi "agentcommander/plugin-api"
)

const notesSchema = `{"type":"object","required":["notes"],"properties":{"notes":{"type":"array","items":{"type":"string"}}},"additionalProperties":false}`

func notes(version int, scope pluginapi.StateSectionScope) Section {
	return Section{StateSection: pluginapi.StateSection{
		ID: "commander.example.notes", Version: version, Scope: scope, Schema: json.RawMessage(notesSchema),
	}}
}

func TestSectionRoundTripsAndSurvivesReopening(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	h, err := Open(dir).Register("commander.example", notes(1, pluginapi.StateSectionScopeDevice))
	if err != nil {
		t.Fatal(err)
	}
	if v, err := h.Get(""); v != nil || err != nil {
		t.Fatalf("empty section = %s, %v", v, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a read created the store's folder: %v", err)
	}
	if err := h.Set("", json.RawMessage(`{ "notes": ["one"] }`)); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir).Register("commander.example", notes(1, pluginapi.StateSectionScopeDevice))
	if err != nil {
		t.Fatal(err)
	}
	if v, err := again.Get(""); err != nil || string(v) != `{"notes":["one"]}` {
		t.Fatalf("reopened = %s, %v", v, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "commander.example", "commander.example.notes.json"))
	if err != nil || !strings.Contains(string(raw), `"format":1,"plugin":"commander.example","section":"commander.example.notes","version":1`) {
		t.Fatalf("file = %s, %v", raw, err)
	}
	if err := again.Set("", nil); err != nil {
		t.Fatal(err)
	}
	if v, _ := again.Get(""); v != nil {
		t.Fatalf("removed value = %s", v)
	}
}

func TestSectionRefusesWhatItsSchemaRefuses(t *testing.T) {
	h, err := Open(t.TempDir()).Register("commander.example", notes(1, pluginapi.StateSectionScopeDevice))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Set("", json.RawMessage(`{"notes":["kept"]}`)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`{"notes":[1]}`, `{"other":true}`, `not json`, `"text"`} {
		if err := h.Set("", json.RawMessage(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	failing := errors.New("plugin refused")
	if err := h.Update("", func(json.RawMessage) (json.RawMessage, error) { return nil, failing }); !errors.Is(err, failing) {
		t.Fatalf("update error = %v", err)
	}
	if v, _ := h.Get(""); string(v) != `{"notes":["kept"]}` {
		t.Fatalf("value after refusals = %s", v)
	}
}

func TestRegisterRefusesMalformedSections(t *testing.T) {
	s := Open(t.TempDir())
	cases := map[string]struct {
		plugin string
		decl   Section
	}{
		"plugin ID":  {"Example", notes(1, pluginapi.StateSectionScopeDevice)},
		"path in ID": {"commander.example", Section{StateSection: pluginapi.StateSection{ID: "../x.y", Version: 1, Scope: "device", Schema: json.RawMessage(notesSchema)}}},
		"scope":      {"commander.example", notes(1, "global")},
		"non-object": {"commander.example", Section{StateSection: pluginapi.StateSection{ID: "commander.example.notes", Version: 1, Scope: "device", Schema: json.RawMessage(`{"type":"string"}`)}}},
		"migration gap": {"commander.example", func() Section {
			d := notes(3, "device")
			d.MigratesFrom = []int{1}
			d.Migrations = map[int]Migration{2: identity}
			return d
		}()},
		"migrate forward": {"commander.example", func() Section { d := notes(1, "device"); d.MigratesFrom = []int{2}; return d }()},
	}
	for name, c := range cases {
		if _, err := s.Register(c.plugin, c.decl); err == nil {
			t.Errorf("%s: registered", name)
		}
	}
	if _, err := s.Register("commander.example", notes(1, "device")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register("commander.example", notes(1, "device")); err == nil {
		t.Fatal("registered the same section twice")
	}
	if _, err := s.Register("commander.other", notes(1, "device")); err != nil {
		t.Fatalf("another plugin's section of the same name: %v", err)
	}
}

func identity(v json.RawMessage) (json.RawMessage, error) { return v, nil }

func TestProjectSectionKeepsOneValuePerProject(t *testing.T) {
	dir := t.TempDir()
	h, err := Open(dir).Register("commander.example", notes(1, pluginapi.StateSectionScopeProject))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Set("", json.RawMessage(`{"notes":[]}`)); err == nil {
		t.Fatal("a project section took no project")
	}
	if err := h.Set("project-a", json.RawMessage(`{"notes":["a"]}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.Set("../project-b", json.RawMessage(`{"notes":["b"]}`)); err != nil {
		t.Fatal(err)
	}
	if v, _ := h.Get("project-a"); string(v) != `{"notes":["a"]}` {
		t.Fatalf("project a = %s", v)
	}
	if v, _ := h.Get("../project-b"); string(v) != `{"notes":["b"]}` {
		t.Fatalf("project b = %s", v)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "commander.example", "commander.example.notes", "*.json"))
	if len(files) != 2 {
		t.Fatalf("project files = %v", files)
	}
	device, err := Open(dir).Register("commander.example", Section{StateSection: pluginapi.StateSection{
		ID: "commander.example.flags", Version: 1, Scope: "device", Schema: json.RawMessage(`{"type":"object"}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := device.Set("project-a", json.RawMessage(`{}`)); err == nil {
		t.Fatal("a device section took a project")
	}
}

// writeVersion stores value as version would have, as an earlier or later
// build did.
func writeVersion(t *testing.T, dir string, version int, value string) string {
	t.Helper()
	path := filepath.Join(dir, "commander.example", "commander.example.notes.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	doc := Document{Format: FormatVersion, Plugin: "commander.example", Section: "commander.example.notes", Version: version, Value: json.RawMessage(value)}
	if err := writeFile(path, doc); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMigrationReadsAnOlderValueAndKeepsItsFileForTheOlderBuild(t *testing.T) {
	dir := t.TempDir()
	path := writeVersion(t, dir, 1, `{"text":"first"}`)
	original, _ := os.ReadFile(path)
	decl := notes(2, "device")
	decl.MigratesFrom = []int{1}
	decl.Migrations = map[int]Migration{1: func(v json.RawMessage) (json.RawMessage, error) {
		var old struct{ Text string }
		if err := json.Unmarshal(v, &old); err != nil {
			return nil, err
		}
		return json.Marshal(map[string][]string{"notes": {old.Text}})
	}}
	h, err := Open(dir).Register("commander.example", decl)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := h.Get(""); err != nil || string(v) != `{"notes":["first"]}` {
		t.Fatalf("migrated = %s, %v", v, err)
	}
	if now, _ := os.ReadFile(path); string(now) != string(original) {
		t.Fatal("a read rewrote the older file")
	}
	if err := h.Update("", func(v json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(strings.Replace(string(v), `"first"`, `"first","second"`, 1)), nil
	}); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(path + ".v1.bak")
	if err != nil || string(backup) != string(original) {
		t.Fatalf("backup = %s, %v", backup, err)
	}
	if v, _ := h.Get(""); string(v) != `{"notes":["first","second"]}` {
		t.Fatalf("after write = %s", v)
	}
	// A later write never replaces the older version's backup.
	if err := h.Set("", json.RawMessage(`{"notes":[]}`)); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(path + ".v1.bak"); string(again) != string(original) {
		t.Fatal("the backup changed")
	}
}

func TestNewerOrUnmigratableValueIsKeptUnread(t *testing.T) {
	for name, c := range map[string]struct {
		stored int
		want   error
	}{
		"newer, after returning to an older build": {3, ErrNewerVersion},
		"older, not in migrates_from":              {1, ErrCannotMigrate},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeVersion(t, dir, c.stored, `{"future":true}`)
			original, _ := os.ReadFile(path)
			h, err := Open(dir).Register("commander.example", notes(2, "device"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.Get(""); !errors.Is(err, c.want) {
				t.Fatalf("get = %v, want %v", err, c.want)
			}
			if err := h.Set("", json.RawMessage(`{"notes":[]}`)); !errors.Is(err, c.want) {
				t.Fatalf("set = %v, want %v", err, c.want)
			}
			if err := h.Set("", nil); !errors.Is(err, c.want) {
				t.Fatalf("remove = %v, want %v", err, c.want)
			}
			if now, _ := os.ReadFile(path); string(now) != string(original) {
				t.Fatal("the stored file changed")
			}
		})
	}
}

func TestFailedWriteKeepsTheEarlierValue(t *testing.T) {
	dir := t.TempDir()
	h, err := Open(dir).Register("commander.example", notes(1, "device"))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Set("", json.RawMessage(`{"notes":["kept"]}`)); err != nil {
		t.Fatal(err)
	}
	pluginDir := filepath.Join(dir, "commander.example")
	if err := os.Chmod(pluginDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(pluginDir, 0o700) })
	if err := h.Set("", json.RawMessage(`{"notes":["lost"]}`)); err == nil {
		t.Skip("the file system allowed a write to a read-only folder")
	}
	if v, _ := h.Get(""); string(v) != `{"notes":["kept"]}` {
		t.Fatalf("after a failed write = %s", v)
	}
}

func TestConcurrentUpdatesAreSerialized(t *testing.T) {
	h, err := Open(t.TempDir()).Register("commander.example", notes(1, "device"))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			err := h.Update("", func(v json.RawMessage) (json.RawMessage, error) {
				var doc struct {
					Notes []string `json:"notes"`
				}
				if v != nil {
					if err := json.Unmarshal(v, &doc); err != nil {
						return nil, err
					}
				}
				doc.Notes = append(doc.Notes, "n")
				return json.Marshal(doc)
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	v, _ := h.Get("")
	var doc struct{ Notes []string }
	if err := json.Unmarshal(v, &doc); err != nil || len(doc.Notes) != 16 {
		t.Fatalf("after concurrent updates = %s, %v", v, err)
	}
}
