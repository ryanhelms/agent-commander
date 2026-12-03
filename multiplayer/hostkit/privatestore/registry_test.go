//go:build darwin || linux

package privatestore

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func registryFixture(t *testing.T) (string, string, *InstanceRegistry) {
	t.Helper()
	base := privateTestDirectory(t)
	home, state := filepath.Join(base, "home"), filepath.Join(base, "State")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	r, err := openInstanceRegistry(home, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if r.dir != nil {
			_ = r.Close()
		}
	})
	return home, state, r
}

func TestRegistryExplicitEnrollmentAliasAndRestart(t *testing.T) {
	home, state, r := registryFixture(t)
	if _, err := r.Resolve(state); !errors.Is(err, ErrRegistryUninitialized) {
		t.Fatalf("uninitialized lookup: %v", err)
	}
	if _, err := r.Enroll(state); !errors.Is(err, ErrRegistryUninitialized) {
		t.Fatalf("uninitialized enroll: %v", err)
	}
	if err := r.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := r.Initialize(); !errors.Is(err, ErrRegistryInitialized) {
		t.Fatalf("reinitialization: %v", err)
	}
	if _, err := r.Resolve(state); !errors.Is(err, ErrInstanceNotEnrolled) {
		t.Fatalf("unenrolled lookup: %v", err)
	}
	id, err := r.Enroll(state)
	if err != nil || !validInstanceID(id) {
		t.Fatalf("enroll %q: %v", id, err)
	}
	alias := state + "-alias"
	if err := os.Symlink(state, alias); err != nil {
		t.Fatal(err)
	}
	got, err := r.Enroll(alias)
	if err != nil || got != id {
		t.Fatalf("alias retry %q: %v", got, err)
	}
	caseAlias := filepath.Join(filepath.Dir(state), "state")
	if info, err := os.Stat(caseAlias); err == nil {
		original, _ := os.Stat(state)
		if os.SameFile(info, original) {
			if got, err := r.Resolve(caseAlias); err != nil || got != id {
				t.Fatalf("case alias %q: %v", got, err)
			}
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openInstanceRegistry(home, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err := reopened.Resolve(state); !errors.Is(err, ErrRegistryConfirmationRequired) {
		t.Fatalf("restart skipped confirmation: %v", err)
	}
	if err := reopened.Confirm(); err != nil {
		t.Fatal(err)
	}
	got, err = reopened.Resolve(state)
	if err != nil || got != id {
		t.Fatalf("restart %q: %v", got, err)
	}
}

func TestRegistryDetectsReplacementAndRelocation(t *testing.T) {
	_, state, r := registryFixture(t)
	if err := r.Initialize(); err != nil {
		t.Fatal(err)
	}
	id, err := r.Enroll(state)
	if err != nil {
		t.Fatal(err)
	}
	moved := state + "-moved"
	if err := os.Rename(state, moved); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Resolve(moved); !errors.Is(err, ErrInstanceRelocated) || got != id {
		t.Fatalf("relocation %q: %v", got, err)
	}
	if got, err := r.Enroll(moved); !errors.Is(err, ErrInstanceRelocated) || got != id {
		t.Fatalf("reenroll moved %q: %v", got, err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Resolve(state); !errors.Is(err, ErrInstanceReplaced) || got != id {
		t.Fatalf("replacement %q: %v", got, err)
	}
	if got, err := r.Enroll(state); !errors.Is(err, ErrInstanceReplaced) || got != id {
		t.Fatalf("reenroll replacement %q: %v", got, err)
	}
}

func TestRegistryMissingOrCorruptStateNeverReinitialized(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*testing.T, string, *InstanceRegistry)
		want   error
	}{
		{"missing snapshot", func(t *testing.T, home string, _ *InstanceRegistry) {
			if err := os.Remove(filepath.Join(home, ".agent-commander", "security", "registry", "instances.json")); err != nil {
				t.Fatal(err)
			}
		}, ErrRegistryRecoveryRequired},
		{"missing marker", func(t *testing.T, home string, _ *InstanceRegistry) {
			if err := os.Remove(filepath.Join(home, ".agent-commander", "security", "registry", "registry.marker")); err != nil {
				t.Fatal(err)
			}
		}, ErrRegistryRecoveryRequired},
		{"corrupt snapshot", func(t *testing.T, _ string, r *InstanceRegistry) {
			if err := r.dir.WriteAtomic("instances.json", []byte(`{"version":1,"version":2}`)); err != nil {
				t.Fatal(err)
			}
		}, ErrRegistryCorrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, state, r := registryFixture(t)
			if err := r.Initialize(); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Enroll(state); err != nil {
				t.Fatal(err)
			}
			tc.change(t, home, r)
			if _, err := r.Resolve(state); !errors.Is(err, tc.want) {
				t.Fatalf("resolve: %v", err)
			}
			if _, err := r.Enroll(state); !errors.Is(err, tc.want) {
				t.Fatalf("enroll: %v", err)
			}
			if err := r.Initialize(); !errors.Is(err, tc.want) {
				t.Fatalf("initialize: %v", err)
			}
		})
	}
}

func TestRegistryConcurrentEnrollmentReturnsOneID(t *testing.T) {
	_, state, r := registryFixture(t)
	if err := r.Initialize(); err != nil {
		t.Fatal(err)
	}
	const count = 8
	type result struct {
		id  string
		err error
	}
	results := make(chan result, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); id, err := r.Enroll(state); results <- result{id, err} }()
	}
	wg.Wait()
	close(results)
	var expected string
	for result := range results {
		if result.err != nil {
			t.Fatal(result.err)
		}
		if expected == "" {
			expected = result.id
		} else if result.id != expected {
			t.Fatalf("different IDs %q and %q", expected, result.id)
		}
	}
}

func TestRegistryRecoversUncertainEnrollmentByLookup(t *testing.T) {
	_, state, r := registryFixture(t)
	if err := r.Initialize(); err != nil {
		t.Fatal(err)
	}
	checks := 0
	r.dir.guard = func(*Directory) error {
		checks++
		if checks == 9 {
			return errors.New("post-rename failure")
		}
		return nil
	}
	if _, err := r.Enroll(state); !errors.Is(err, ErrWriteUncertain) {
		t.Fatalf("uncertain enrollment: %v (checks %d)", err, checks)
	}
	r.dir.guard = nil
	if _, err := r.Resolve(state); !errors.Is(err, ErrRegistryConfirmationRequired) {
		t.Fatalf("uncertain write was silently accepted: %v", err)
	}
	if _, err := r.Enroll(state); !errors.Is(err, ErrRegistryConfirmationRequired) {
		t.Fatalf("uncertain retry was silently accepted: %v", err)
	}
	if err := r.Confirm(); err != nil {
		t.Fatal(err)
	}
	id, err := r.Resolve(state)
	if err != nil || !validInstanceID(id) {
		t.Fatalf("recover enrollment %q: %v", id, err)
	}
	if retryID, err := r.Enroll(state); err != nil || retryID != id {
		t.Fatalf("retry enrollment %q: %v", retryID, err)
	}
}

func TestRegistryNilReceiver(t *testing.T) {
	var r *InstanceRegistry
	if err := r.Close(); err == nil {
		t.Fatal("nil close succeeded")
	}
	if err := r.Initialize(); err == nil {
		t.Fatal("nil initialize succeeded")
	}
	if err := r.Confirm(); err == nil {
		t.Fatal("nil confirm succeeded")
	}
	if _, err := r.Resolve("/"); err == nil {
		t.Fatal("nil resolve succeeded")
	}
	if _, err := r.Enroll("/"); err == nil {
		t.Fatal("nil enroll succeeded")
	}
}

func TestRegistryConfirmationFailureDoesNotAuthorize(t *testing.T) {
	_, state, r := registryFixture(t)
	if err := r.Initialize(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Enroll(state); err != nil {
		t.Fatal(err)
	}
	originalSync := r.syncEntry
	r.syncEntry = func(string, int64) error { return errors.New("injected fsync failure") }
	if err := r.Confirm(); err == nil {
		t.Fatal("confirmation unexpectedly succeeded")
	}
	r.syncEntry = originalSync
	if _, err := r.Resolve(state); !errors.Is(err, ErrRegistryConfirmationRequired) {
		t.Fatalf("failed confirmation authorized: %v", err)
	}
	if err := r.Confirm(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Resolve(state); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryInterruptedInitializationRequiresRecovery(t *testing.T) {
	_, state, r := registryFixture(t)
	checks := 0
	r.dir.guard = func(*Directory) error {
		checks++
		if checks == 8 {
			return errors.New("interrupted initialization")
		}
		return nil
	}
	if err := r.Initialize(); err == nil {
		t.Fatal("initialization unexpectedly succeeded")
	}
	r.dir.guard = nil
	if _, err := r.Resolve(state); !errors.Is(err, ErrRegistryRecoveryRequired) {
		t.Fatalf("partial initialization: %v", err)
	}
	if err := r.Initialize(); !errors.Is(err, ErrRegistryRecoveryRequired) {
		t.Fatalf("automatic replacement: %v", err)
	}
}
