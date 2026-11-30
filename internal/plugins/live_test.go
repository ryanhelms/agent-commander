package plugins

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"

	"agentcommander/internal/toolregistry"
)

func readRegistry(t *testing.T, host *Host, state string) (*Set, toolregistry.Project) {
	t.Helper()
	set, err := host.Read()
	if err != nil {
		t.Fatal(err)
	}
	registry, err := toolregistry.Load(state, set.Tools...)
	if err != nil {
		t.Fatal(err)
	}
	grants := registry.Grants()
	if len(grants) == 0 {
		t.Fatal("nothing bound")
	}
	return set, registry.Project(grants[0].Project)
}

func echoPID(t *testing.T, project toolregistry.Project) int {
	t.Helper()
	out, err := runTool(t, project, "example.hello.echo", 10*time.Second, `{"text":"hi"}`)
	if err != nil {
		t.Fatal(err)
	}
	return int(out["pid"].(float64))
}

// A service reads installed.json again after each change. Unchanged plugin
// versions keep their process; a replaced version keeps running for the
// generations that still hold it, and stops once none does.
func TestReadSharesProcessesAndRetainStopsReplacedVersions(t *testing.T) {
	state, project := t.TempDir(), t.TempDir()
	first := install(t, state, "example.hello")
	if err := Grant(state, "example.hello.echo", 1, project, nil); err != nil {
		t.Fatal(err)
	}
	host := NewHost(state)
	defer host.Close()
	oldSet, oldTools := readRegistry(t, host, state)
	oldPID := echoPID(t, oldTools)

	_, again := readRegistry(t, host, state)
	if pid := echoPID(t, again); pid != oldPID {
		t.Fatalf("an unchanged plugin restarted: pid %d, then %d", oldPID, pid)
	}

	if _, err := installPackage(t, state, "example.hello", func(m *Manifest) { m.Version = "1.1.0" }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first.Dir(state)); err != nil {
		t.Fatalf("the previous version was not kept: %v", err)
	}
	newSet, newTools := readRegistry(t, host, state)
	newPID := echoPID(t, newTools)
	if newPID == oldPID {
		t.Fatal("the upgrade reused the old process")
	}

	// A worker that started with 1.0.0 keeps calling it.
	host.Retain(oldSet, newSet)
	if pid := echoPID(t, oldTools); pid != oldPID {
		t.Fatalf("the old version moved to pid %d", pid)
	}
	if host.Running() != 2 {
		t.Fatalf("running = %d, want both versions", host.Running())
	}

	// Once no generation holds 1.0.0, its process stops.
	host.Retain(newSet)
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(oldPID, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("process %d of the replaced version still runs", oldPID)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := runTool(t, oldTools, "example.hello.echo", time.Second, `{"text":"hi"}`); !errors.Is(err, toolregistry.ErrUnavailable) {
		t.Fatalf("a stopped version answered: %v", err)
	}
	if pid := echoPID(t, newTools); pid != newPID {
		t.Fatalf("the current version restarted: pid %d, then %d", newPID, pid)
	}
	if host.Running() != 1 {
		t.Fatalf("running = %d, want only the current version", host.Running())
	}

	// A second upgrade keeps only the version it replaced.
	if _, err := installPackage(t, state, "example.hello", func(m *Manifest) { m.Version = "1.2.0" }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first.Dir(state)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("version 1.0.0 is still on disk: %v", err)
	}
	kept := first
	kept.Version = "1.1.0"
	if _, err := os.Stat(kept.Dir(state)); err != nil {
		t.Fatalf("version 1.1.0 was not kept: %v", err)
	}
	if _, err := os.Stat(first.DataDir(state)); err != nil {
		t.Fatalf("the plugin's data went with the old versions: %v", err)
	}
}
