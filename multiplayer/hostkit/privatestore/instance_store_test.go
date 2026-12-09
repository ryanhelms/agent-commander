//go:build darwin || linux

package privatestore

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func instanceStoreFixture(t *testing.T) (string, string) {
	t.Helper()
	home, state, r := registryFixture(t)
	if err := r.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return home, state
}

func TestInstanceStoreLifecycleAndLocks(t *testing.T) {
	home, state := instanceStoreFixture(t)
	dir, err := initializeInstanceStore(home, state, noCheckouts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteAtomic("policy", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteAtomic("INSTANCE.MARKER", []byte("bad")); err == nil {
		t.Fatal("overwrote reserved marker")
	}
	if duplicate, err := initializeInstanceStore(home, state, noCheckouts, nil); !errors.Is(err, ErrInstanceStoreInitialized) {
		if duplicate != nil {
			duplicate.Close()
		}
		t.Fatalf("duplicate initialization: %v", err)
	}
	if other, err := openInstanceStore(home, state, noCheckouts); !errors.Is(err, ErrStoreBusy) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("lock contention: %v", err)
	}
	if err := dir.Close(); err != nil {
		t.Fatal(err)
	}
	alias := state + "-alias"
	if err := os.Symlink(state, alias); err != nil {
		t.Fatal(err)
	}
	dir, err = openInstanceStore(home, alias, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if data, err := dir.Read("policy", 10); err != nil || string(data) != "one" {
		t.Fatalf("reopened %q: %v", data, err)
	}
}

func TestInstanceStoreMissingOrMismatchedMarker(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "mismatched"}[corrupt], func(t *testing.T) {
			home, state := instanceStoreFixture(t)
			dir, err := initializeInstanceStore(home, state, noCheckouts, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := dir.Close(); err != nil {
				t.Fatal(err)
			}
			_, record, err := getInstanceStoreRecord(home, state, noCheckouts)
			if err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(home, ".agent-commander", "security", "instances", record.ID, instanceMarker)
			if corrupt {
				err = os.WriteFile(marker, []byte("wrong"), 0600)
			} else {
				err = os.Remove(marker)
			}
			if err != nil {
				t.Fatal(err)
			}
			if dir, err := openInstanceStore(home, state, noCheckouts); !errors.Is(err, ErrInstanceStoreRecoveryRequired) {
				if dir != nil {
					dir.Close()
				}
				t.Fatalf("marker accepted: %v", err)
			}
		})
	}
}

func TestInstanceStoreCrashPointsRequireExplicitRecovery(t *testing.T) {
	for _, stage := range []string{"pending", "directory", "marker", "active"} {
		t.Run(stage, func(t *testing.T) {
			home, state := instanceStoreFixture(t)
			crash := errors.New("simulated crash")
			if dir, err := initializeInstanceStore(home, state, noCheckouts, func(at string) error {
				if at == stage {
					return crash
				}
				return nil
			}); !errors.Is(err, crash) {
				if dir != nil {
					dir.Close()
				}
				t.Fatalf("crash injection: %v", err)
			}
			dir, err := openInstanceStore(home, state, noCheckouts)
			if stage == "active" {
				if err != nil {
					t.Fatal(err)
				}
				dir.Close()
				return
			}
			if !errors.Is(err, ErrInstanceStoreRecoveryRequired) {
				if dir != nil {
					dir.Close()
				}
				t.Fatalf("pending open: %v", err)
			}
			if dir, err := initializeInstanceStore(home, state, noCheckouts, nil); !errors.Is(err, ErrInstanceStoreRecoveryRequired) {
				if dir != nil {
					dir.Close()
				}
				t.Fatalf("pending reinitialize: %v", err)
			}
			dir, err = recoverInstanceStore(home, state, noCheckouts)
			if err != nil {
				t.Fatal(err)
			}
			dir.Close()
		})
	}
}

func TestPendingRecoveryPreservesExistingRecords(t *testing.T) {
	home, state := instanceStoreFixture(t)
	crash := errors.New("simulated crash")
	if _, err := initializeInstanceStore(home, state, noCheckouts, func(stage string) error {
		if stage == "directory" {
			return crash
		}
		return nil
	}); !errors.Is(err, crash) {
		t.Fatal(err)
	}
	_, record, err := getInstanceStoreRecord(home, state, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".agent-commander", "security", "instances", record.ID, "policy")
	if err := os.WriteFile(path, []byte("do not replace"), 0600); err != nil {
		t.Fatal(err)
	}
	if dir, err := recoverInstanceStore(home, state, noCheckouts); !errors.Is(err, ErrInstanceStoreRecoveryRequired) {
		if dir != nil {
			dir.Close()
		}
		t.Fatalf("recovery accepted record: %v", err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "do not replace" {
		t.Fatalf("record changed %q: %v", raw, err)
	}
}

func TestInstanceStoreRejectsStateDirectoryReplacement(t *testing.T) {
	home, state := instanceStoreFixture(t)
	dir, err := initializeInstanceStore(home, state, noCheckouts, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := os.Rename(state, state+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteAtomic("policy", []byte("bad")); !errors.Is(err, ErrInstanceReplaced) {
		t.Fatalf("accepted replaced state: %v", err)
	}
}

func TestInstanceStoreRegistryLockAndMissingStore(t *testing.T) {
	home, state, r := registryFixture(t)
	if err := r.Initialize(); err != nil {
		t.Fatal(err)
	}
	if _, err := initializeInstanceStore(home, state, noCheckouts, nil); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("registry contention: %v", err)
	}
	if _, err := r.Enroll(state); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := openInstanceStore(home, state, noCheckouts); !errors.Is(err, ErrInstanceStoreUninitialized) {
		t.Fatalf("opened uninitialized store: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".agent-commander", "security", "instances")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("open created instance directory: %v", err)
	}
}

func TestInstanceStoreProcessInitialization(t *testing.T) {
	if mode := os.Getenv("COMMANDER_INSTANCE_PROCESS_MODE"); mode != "" {
		home, state := os.Getenv("COMMANDER_INSTANCE_HOME"), os.Getenv("COMMANDER_INSTANCE_STATE")
		if mode == "interrupt" {
			_, err := initializeInstanceStore(home, state, noCheckouts, func(at string) error {
				if at == "marker" {
					os.Exit(0)
				}
				return nil
			})
			t.Fatalf("interruption not reached: %v", err)
		}
		var dir *Directory
		var err error
		if mode == "recover" {
			dir, err = recoverInstanceStore(home, state, noCheckouts)
		} else {
			dir, err = initializeInstanceStore(home, state, noCheckouts, nil)
		}
		if err == nil {
			if dir == nil {
				t.Fatal("instance operation returned no handle")
			}
			if err := dir.Close(); err != nil {
				t.Fatal(err)
			}
			os.Exit(0)
		}
		if dir != nil {
			_ = dir.Close()
			t.Fatal("instance operation returned a handle with an error")
		}
		if code := fixtureRefusalCode(err); code != 1 {
			os.Exit(code)
		}
		t.Fatal(err)
	}
	t.Run("interrupted", func(t *testing.T) {
		home, state := instanceStoreFixture(t)
		cmd := exec.Command(os.Args[0], "-test.run=^TestInstanceStoreProcessInitialization$")
		cmd.Env = append(os.Environ(), "COMMANDER_INSTANCE_PROCESS_MODE=interrupt", "COMMANDER_INSTANCE_HOME="+home, "COMMANDER_INSTANCE_STATE="+state)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child: %v: %s", err, out)
		}
		dir, err := recoverInstanceStore(home, state, noCheckouts)
		if err != nil {
			t.Fatal(err)
		}
		dir.Close()
	})
	for _, mode := range []string{"initialize", "recover", "recover-key"} {
		t.Run("concurrent-"+mode, func(t *testing.T) {
			home, state := instanceStoreFixture(t)
			var originalID, originalRevision string
			var originalMarker, originalKey []byte
			defer func() { clear(originalKey) }()
			childMode := mode
			if mode == "recover" || mode == "recover-key" {
				childMode = "recover"
				checkpoint := "marker"
				if mode == "recover-key" {
					checkpoint = "key"
				}
				interrupted := errors.New("stop")
				interruptedDir, initErr := initializeInstanceStore(home, state, noCheckouts, func(at string) error {
					if at == checkpoint {
						return interrupted
					}
					return nil
				})
				if interruptedDir != nil {
					_ = interruptedDir.Close()
					t.Fatal("interrupted initialization returned a handle")
				}
				if !onlyFixtureSentinel(initErr, interrupted) {
					t.Fatalf("unexpected interruption result: %v", initErr)
				}
				_, original, err := getInstanceStoreRecord(home, state, noCheckouts)
				if err != nil || original.StoreState != "pending" {
					t.Fatalf("original pending instance unavailable: %v", err)
				}
				originalID, originalRevision = original.ID, original.StoreRevision
				namespace, err := openInstanceNamespace(home, original.ID, noCheckouts)
				if err != nil || namespace == nil {
					t.Fatalf("original namespace unavailable: %v", err)
				}
				var exists bool
				originalMarker, exists, err = namespace.ReadEntry(instanceMarker, 1024)
				if err == nil && exists && len(originalMarker) > 0 && mode == "recover-key" {
					originalKey, exists, err = namespace.ReadEntry(instanceKey, 32)
					if err == nil && (!exists || len(originalKey) != 32) {
						err = errors.New("original key unavailable or malformed")
					}
				}
				closeErr := namespace.Close()
				if err != nil || closeErr != nil || !exists || len(originalMarker) == 0 {
					t.Fatalf("original marker unavailable: read=%v close=%v", err, closeErr)
				}
			}
			start := make(chan struct{})
			results := make(chan int, 2)
			var wg sync.WaitGroup
			for i := 0; i < 2; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					cmd := exec.Command(os.Args[0], "-test.run=^TestInstanceStoreProcessInitialization$")
					cmd.Env = append(os.Environ(), "COMMANDER_INSTANCE_PROCESS_MODE="+childMode, "COMMANDER_INSTANCE_HOME="+home, "COMMANDER_INSTANCE_STATE="+state)
					if err := cmd.Run(); err == nil {
						results <- 0
					} else if exit, ok := err.(*exec.ExitError); ok {
						results <- exit.ExitCode()
					} else {
						results <- -1
					}
				}()
			}
			close(start)
			wg.Wait()
			close(results)
			ok, refused := 0, 0
			for code := range results {
				if code == 0 {
					ok++
				} else if code == 3 || code == 4 || code == 5 {
					refused++
				} else {
					t.Fatalf("unexpected child status %d", code)
				}
			}
			// The separately acquired nonblocking locks allow both callers to
			// refuse, even after one has committed a transition. Never infer a
			// rollback from a refusal; inspect the final state below.
			if ok > 1 || ok+refused != 2 {
				t.Fatalf("concurrent results: %d initialized, %d refused", ok, refused)
			}
			assertRecoverableInstanceAfterRace(t, home, state, originalID, originalRevision, originalMarker, originalKey, ok)
		})
	}
}

// This real-filesystem fixture creates disposable authentication material.
// It assumes a private test root and no third-party process or writer.
func assertRecoverableInstanceAfterRace(t *testing.T, home, state, originalID, originalRevision string, originalMarker, originalKey []byte, successes int) {
	t.Helper()
	snapshot, record, err := getInstanceStoreRecord(home, state, noCheckouts)
	if err != nil || len(snapshot.Instances) != 1 || (record.StoreState != "pending" && record.StoreState != "active") {
		t.Fatalf("incoherent instance after race: %v", err)
	}
	if originalID != "" && (record.ID != originalID || record.StoreRevision != originalRevision) {
		t.Fatal("recovery changed the pending instance identity")
	}
	if successes == 1 && record.StoreState != "active" {
		t.Fatal("a successful child left the instance pending")
	}

	// If a child created the key before losing the race, recovery must keep it.
	var previousKey []byte
	defer func() {
		for i := range previousKey {
			previousKey[i] = 0
		}
	}()
	namespace, err := openInstanceNamespace(home, record.ID, noCheckouts)
	if err == nil {
		if namespace == nil {
			t.Fatal("instance namespace returned no handle")
		}
		if originalMarker != nil {
			marker, exists, markerErr := namespace.ReadEntry(instanceMarker, 1024)
			if markerErr != nil || !exists || !bytes.Equal(marker, originalMarker) {
				_ = namespace.Close()
				t.Fatalf("original marker changed or disappeared: %v", markerErr)
			}
		}
		var exists bool
		previousKey, exists, err = namespace.ReadEntry(instanceKey, 32)
		closeErr := namespace.Close()
		if err != nil || closeErr != nil || (exists && len(previousKey) != 32) || (originalKey != nil && (!exists || !bytes.Equal(previousKey, originalKey))) {
			t.Fatal("existing fixture key is unavailable or malformed")
		}
		if !exists {
			previousKey = nil
		}
	} else if originalMarker != nil || record.StoreState != "pending" || !onlyFixtureSentinel(err, ErrInstanceStoreRecoveryRequired) {
		t.Fatalf("instance namespace unavailable: %v", err)
	}
	var dir *Directory
	if record.StoreState == "pending" {
		opened, openErr := openInstanceStore(home, state, noCheckouts)
		if opened != nil {
			_ = opened.Close()
			t.Fatal("pending instance returned a handle")
		}
		if !onlyFixtureSentinel(openErr, ErrInstanceStoreRecoveryRequired) {
			t.Fatalf("pending instance returned an unexpected error: %v", openErr)
		}
		dir, err = recoverInstanceStore(home, state, noCheckouts)
	} else {
		dir, err = openInstanceStore(home, state, noCheckouts)
	}
	if err != nil || dir == nil {
		t.Fatalf("explicit recovery or open failed: %v", err)
	}
	key, exists, readErr := dir.ReadEntry(instanceKey, 32)
	defer func() {
		for i := range key {
			key[i] = 0
		}
	}()
	marker, markerExists, markerErr := dir.ReadEntry(instanceMarker, 1024)
	closeErr := dir.Close()
	if readErr != nil || markerErr != nil || closeErr != nil || !exists || len(key) != 32 || !markerExists || len(marker) == 0 || (previousKey != nil && !bytes.Equal(previousKey, key)) {
		t.Fatal("instance key was unavailable or changed")
	}

	finalSnapshot, final, err := getInstanceStoreRecord(home, state, noCheckouts)
	if err != nil || len(finalSnapshot.Instances) != 1 || final.StoreState != "active" ||
		final.ID != record.ID || final.StoreRevision != record.StoreRevision || final.Path != record.Path || final.Identity != record.Identity ||
		(record.StoreState == "active" && final.KeyDigest != record.KeyDigest) {
		t.Fatalf("instance identity or state changed after recovery: %v", err)
	}
	reopened, err := openInstanceStore(home, state, noCheckouts)
	if err != nil || reopened == nil {
		t.Fatalf("active instance did not reopen: %v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	duplicate, duplicateErr := initializeInstanceStore(home, state, noCheckouts, nil)
	if duplicate != nil {
		_ = duplicate.Close()
		t.Fatal("duplicate initialization returned a handle")
	}
	if !onlyFixtureSentinel(duplicateErr, ErrInstanceStoreInitialized) {
		t.Fatalf("duplicate initialization was not cleanly refused: %v", duplicateErr)
	}
	afterSnapshot, afterRecord, err := getInstanceStoreRecord(home, state, noCheckouts)
	if err != nil || len(afterSnapshot.Instances) != 1 || afterRecord != final {
		t.Fatalf("duplicate initialization changed the instance: %v", err)
	}
	after, err := openInstanceStore(home, state, noCheckouts)
	if err != nil || after == nil {
		t.Fatalf("instance did not reopen after duplicate initialization: %v", err)
	}
	afterMarker, afterMarkerExists, markerErr := after.ReadEntry(instanceMarker, 1024)
	afterKey, afterKeyExists, keyErr := after.ReadEntry(instanceKey, 32)
	defer func() { clear(afterKey) }()
	closeErr = after.Close()
	if markerErr != nil || keyErr != nil || closeErr != nil || !afterMarkerExists || !afterKeyExists ||
		!bytes.Equal(afterMarker, marker) || !bytes.Equal(afterKey, key) {
		t.Fatal("duplicate initialization changed or made the marker or key unavailable")
	}
}

// Classify only error trees made entirely of the same known sentinel. A
// joined independent close/write error must not be hidden by errors.Is.
func onlyFixtureSentinel(err, expected error) bool {
	if expected == nil {
		return false
	}
	target := reflect.ValueOf(expected)
	if target.Kind() != reflect.Pointer || target.IsNil() {
		return false
	}
	leaves, nodes := 0, 0
	var visit func(error, int) bool
	visit = func(current error, depth int) bool {
		if current == nil || depth > 64 {
			return false
		}
		nodes++
		if nodes > 128 {
			return false
		}
		v := reflect.ValueOf(current)
		switch v.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
			if v.IsNil() {
				return false
			}
		}
		if multi, ok := current.(interface{ Unwrap() []error }); ok {
			children := multi.Unwrap()
			if len(children) == 0 {
				return false
			}
			for _, child := range children {
				if !visit(child, depth+1) {
					return false
				}
			}
			return true
		}
		if single, ok := current.(interface{ Unwrap() error }); ok {
			return visit(single.Unwrap(), depth+1)
		}
		if v.Kind() != reflect.Pointer || v.Type() != target.Type() || v.Pointer() != target.Pointer() {
			return false
		}
		leaves++
		return true
	}
	return visit(err, 0) && leaves > 0
}

func fixtureRefusalCode(err error) int {
	for _, item := range []struct {
		err  error
		code int
	}{
		{ErrStoreBusy, 3}, {ErrInstanceStoreInitialized, 4}, {ErrInstanceStoreRecoveryRequired, 5},
	} {
		if onlyFixtureSentinel(err, item.err) {
			return item.code
		}
	}
	return 1
}

type uncomparableFixtureError struct{ data []byte }

func (uncomparableFixtureError) Error() string { return "synthetic failure" }

type nilFixtureError struct{}

func (*nilFixtureError) Error() string { return "synthetic nil" }
func (*nilFixtureError) Unwrap() error { panic("nil error was unwrapped") }

type cyclicFixtureError struct{}

func (e *cyclicFixtureError) Error() string { return "synthetic cycle" }
func (e *cyclicFixtureError) Unwrap() error { return e }

func TestInstanceFixtureRefusalClassificationMemory(t *testing.T) {
	other := errors.New("synthetic close failure")
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"busy", ErrStoreBusy, 3},
		{"wrapped", fmt.Errorf("context: %w", ErrStoreBusy), 3},
		{"joined same", errors.Join(ErrStoreBusy, ErrStoreBusy), 3},
		{"joined nil", errors.Join(ErrStoreBusy, nil), 3},
		{"initialized", ErrInstanceStoreInitialized, 4},
		{"recovery required", ErrInstanceStoreRecoveryRequired, 5},
		{"independent close", errors.Join(ErrStoreBusy, other), 1},
		{"uncertain write", errors.Join(ErrStoreBusy, ErrWriteUncertain), 1},
		{"mixed refusals", errors.Join(ErrStoreBusy, ErrInstanceStoreInitialized), 1},
		{"uncomparable", uncomparableFixtureError{data: []byte{1}}, 1},
		{"typed nil", (*nilFixtureError)(nil), 1},
		{"cycle", &cyclicFixtureError{}, 1},
		{"nil", nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fixtureRefusalCode(tc.err); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}
