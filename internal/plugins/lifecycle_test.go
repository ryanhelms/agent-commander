package plugins

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Disabling leaves the plugin out of every read but keeps its files, data and
// grants; an upgrade keeps it disabled; enabling restores its tools.
func TestDisableKeepsDataAndEnableRestoresTools(t *testing.T) {
	state, project := t.TempDir(), t.TempDir()
	record := install(t, state, "example.hello")
	if err := Grant(state, "example.hello.echo", 1, project, nil); err != nil {
		t.Fatal(err)
	}
	if err := ensurePrivateDir(record.DataDir(state)); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(record.DataDir(state), "cache.json")
	if err := os.WriteFile(kept, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	host := NewHost(state)
	t.Cleanup(host.Close)
	if _, err := host.Read(); err != nil || host.Running() != 1 {
		t.Fatalf("enabled: running %d, %v", host.Running(), err)
	}

	disabled, err := SetEnabled(state, "example.hello", false)
	if err != nil || !disabled.Disabled {
		t.Fatalf("disable: %+v %v", disabled, err)
	}
	set, err := host.Read()
	if err != nil {
		t.Fatal(err)
	}
	// Once no generation holds the enabled read, its process stops.
	host.Retain(set)
	if host.Running() != 0 {
		t.Fatalf("a disabled plugin keeps %d supervisors", host.Running())
	}
	if len(set.Records) != 0 || len(set.Tools) != 0 || len(set.Disabled) != 1 {
		t.Fatalf("a disabled plugin was read: records %d, tools %d, disabled %d", len(set.Records), len(set.Tools), len(set.Disabled))
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("disabling lost the plugin's data: %v", err)
	}
	if grants, err := Grants(state); err != nil || len(grants) != 1 {
		t.Fatalf("disabling changed the grants: %+v %v", grants, err)
	}
	if again, err := SetEnabled(state, "example.hello", false); err != nil || !again.Disabled {
		t.Fatalf("a second disable: %+v %v", again, err)
	}

	if _, err := installPackage(t, state, "example.hello", func(m *Manifest) { m.Version = "1.1.0" }); err != nil {
		t.Fatal(err)
	}
	if records, _ := List(state); len(records) != 1 || records[0].Version != "1.1.0" || !records[0].Disabled {
		t.Fatalf("an upgrade did not keep the plugin disabled: %+v", records)
	}

	if enabled, err := SetEnabled(state, "example.hello", true); err != nil || enabled.Disabled {
		t.Fatalf("enable: %+v %v", enabled, err)
	}
	if _, registry := loadRegistry(t, state); len(registry.Project(project).Descriptors()) != 1 {
		t.Fatalf("enabling did not restore the granted tool: %+v", registry.Project(project).Descriptors())
	}
	if _, err := SetEnabled(state, "example.absent", true); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("enable of an absent plugin: %v", err)
	}
}

func TestStateOf(t *testing.T) {
	for _, c := range []struct {
		record  Record
		problem string
		running bool
		want    State
	}{
		{Record{}, "", false, StateEnabled},
		{Record{}, "", true, StateRunning},
		{Record{}, "refused", true, StateDegraded},
		{Record{Disabled: true}, "refused", true, StateDisabled},
	} {
		if got := StateOf(c.record, c.problem, c.running); got != c.want {
			t.Errorf("StateOf(%+v, %q, %v) = %s, want %s", c.record, c.problem, c.running, got, c.want)
		}
	}
}
