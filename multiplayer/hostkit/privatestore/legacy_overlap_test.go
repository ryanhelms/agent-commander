//go:build darwin || linux

package privatestore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRejectLegacyOverlapPhysicalRelationships(t *testing.T) {
	base := privateTestDirectory(t)
	protected := filepath.Join(base, "protected")
	child := filepath.Join(protected, "child")
	other := filepath.Join(base, "other")
	for _, dir := range []string{protected, child, other} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, source string
		overlap      bool
	}{
		{"same", protected, true},
		{"source ancestor", base, true},
		{"source descendant", child, true},
		{"disjoint", other, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dst, err := OpenDirectory(protected)
			if err != nil {
				t.Fatal(err)
			}
			defer dst.Close()
			src, err := OpenLegacyDirectory(tc.source)
			if err != nil {
				t.Fatal(err)
			}
			defer src.Close()
			dst.mu.Lock()
			src.dir.mu.Lock()
			err = rejectLegacyOverlap(dst, src.dir)
			src.dir.mu.Unlock()
			dst.mu.Unlock()
			if tc.overlap && !errors.Is(err, ErrLegacyOverlap) || !tc.overlap && err != nil {
				t.Fatalf("overlap result: %v", err)
			}
		})
	}
}

func TestRejectLegacyOverlapCaseAlias(t *testing.T) {
	base := privateTestDirectory(t)
	protected, alias := filepath.Join(base, "CaseAlias"), filepath.Join(base, "casealias")
	if err := os.Mkdir(protected, 0700); err != nil {
		t.Fatal(err)
	}
	actual, err := os.Stat(protected)
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.Stat(alias)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("filesystem is case-sensitive")
	}
	if err != nil || !os.SameFile(actual, other) {
		t.Fatal("case alias did not identify the same directory")
	}
	dst, err := OpenDirectory(protected)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	src, err := OpenLegacyDirectory(alias)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst.mu.Lock()
	src.dir.mu.Lock()
	err = rejectLegacyOverlap(dst, src.dir)
	src.dir.mu.Unlock()
	dst.mu.Unlock()
	if !errors.Is(err, ErrLegacyOverlap) {
		t.Fatalf("case alias: %v", err)
	}
}

func TestCheckLegacyDirectoryRejectsOverlappingEnrolledSource(t *testing.T) {
	for _, sourceKind := range []string{"home", "commander"} {
		for _, recovery := range []bool{false, true} {
			name := sourceKind
			if recovery {
				name += "/recovery"
			} else {
				name += "/normal"
			}
			t.Run(name, func(t *testing.T) {
				base := privateTestDirectory(t)
				home := filepath.Join(base, "home")
				if err := os.Mkdir(home, 0700); err != nil {
					t.Fatal(err)
				}
				state := home
				if sourceKind == "commander" {
					state = filepath.Join(home, ".agent-commander")
					if err := os.Mkdir(state, 0700); err != nil {
						t.Fatal(err)
					}
				}
				registry, err := openInstanceRegistry(home, noCheckouts)
				if err != nil {
					t.Fatal(err)
				}
				if err := registry.Initialize(); err != nil {
					t.Fatal(err)
				}
				if err := registry.Close(); err != nil {
					t.Fatal(err)
				}
				dir, err := initializeInstanceStore(home, state, noCheckouts, nil)
				if err != nil {
					t.Fatal(err)
				}
				store, err := newInstanceStore(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer store.Close()
				source, err := OpenLegacyDirectory(state)
				if err != nil {
					t.Fatal(err)
				}
				defer source.Close()
				if !recovery {
					if err := store.CheckLegacyDirectory(source); !errors.Is(err, ErrLegacyOverlap) {
						t.Fatalf("overlapping source accepted: %v", err)
					}
					return
				}
				store.checkpoint = func(stage string) error {
					if stage == "intent" {
						return errors.New("interrupt")
					}
					return nil
				}
				if err := setRecord(store, "replacement"); !errors.Is(err, ErrWriteUncertain) {
					t.Fatalf("interrupt: %v", err)
				}
				pending, exists, err := store.Pending()
				if err != nil || !exists {
					t.Fatalf("pending: %t %v", exists, err)
				}
				wrong := pending
				wrong.Record = "other-feature"
				if err := store.CheckLegacyDirectoryForRecovery(source, wrong); !errors.Is(err, ErrTransactionIdentityMismatch) {
					t.Fatalf("pending identity ignored: %v", err)
				}
				if err := store.CheckLegacyDirectoryForRecovery(source, pending); !errors.Is(err, ErrLegacyOverlap) {
					t.Fatalf("overlapping recovery source accepted: %v", err)
				}
				if _, exists, err := store.Pending(); err != nil || !exists {
					t.Fatalf("overlap check cleared intent: %t %v", exists, err)
				}
			})
		}
	}
}
