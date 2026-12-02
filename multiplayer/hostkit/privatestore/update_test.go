//go:build darwin || linux

package privatestore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
)

func TestUpdateAtomicConcurrentHandles(t *testing.T) {
	dir, err := OpenDirectory(privateTestDirectory(t))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	// Separate logical clients share the same Directory and mutex.
	handles := []*Directory{dir, dir, dir, dir, dir, dir}
	const iterations = 12
	errs := make(chan error, len(handles))
	var wg sync.WaitGroup
	for _, handle := range handles {
		wg.Add(1)
		go func(handle *Directory) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				if err := handle.UpdateAtomic("counter", 32, func(raw []byte, exists bool) ([]byte, error) {
					if !exists {
						return []byte("1"), nil
					}
					n, err := strconv.Atoi(string(raw))
					if err != nil {
						return nil, err
					}
					return []byte(strconv.Itoa(n + 1)), nil
				}); err != nil {
					errs <- err
					return
				}
			}
		}(handle)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	got, err := dir.Read("counter", 32)
	if err != nil || string(got) != strconv.Itoa(len(handles)*iterations) {
		t.Fatalf("counter %q: %v", got, err)
	}
}

func TestUpdateAtomicErrorsAndMissingRecord(t *testing.T) {
	dir, err := OpenDirectory(privateTestDirectory(t))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	failure := errors.New("callback failed")
	if err := dir.UpdateAtomic("state", 8, func(data []byte, exists bool) ([]byte, error) {
		if data != nil || exists {
			t.Fatal("missing record reported as present")
		}
		return nil, failure
	}); !errors.Is(err, failure) {
		t.Fatalf("callback error: %v", err)
	}
	if _, err := dir.Read("state", 8); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("callback failure created record: %v", err)
	}
	if err := dir.UpdateAtomic("state", 8, func([]byte, bool) ([]byte, error) { return []byte("before"), nil }); err != nil {
		t.Fatal(err)
	}
	if err := dir.UpdateAtomic("state", 8, func([]byte, bool) ([]byte, error) { return nil, failure }); !errors.Is(err, failure) {
		t.Fatalf("callback error: %v", err)
	}
	if err := dir.UpdateAtomic("state", 8, func([]byte, bool) ([]byte, error) { return []byte("too long!"), nil }); err == nil {
		t.Fatal("accepted oversized output")
	}
	if got, err := dir.Read("state", 8); err != nil || string(got) != "before" {
		t.Fatalf("unchanged record %q: %v", got, err)
	}
	called := false
	if err := dir.UpdateAtomic("state", 3, func([]byte, bool) ([]byte, error) { called = true; return nil, nil }); err == nil || called {
		t.Fatal("accepted oversized input or called callback")
	}
	if err := dir.UpdateAtomic("state", 8, nil); err == nil {
		t.Fatal("accepted nil callback")
	}
	if err := dir.UpdateAtomic("../state", 8, func([]byte, bool) ([]byte, error) { return nil, nil }); err == nil {
		t.Fatal("accepted invalid name")
	}
	if err := dir.UpdateAtomic("state", -1, func([]byte, bool) ([]byte, error) { return nil, nil }); err == nil {
		t.Fatal("accepted invalid size")
	}
}

func TestUpdateAtomicMissingParentDoesNotInitialize(t *testing.T) {
	base := privateTestDirectory(t)
	parent := filepath.Join(base, "parent")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := OpenDirectory(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := os.Rename(parent, parent+"-moved"); err != nil {
		t.Fatal(err)
	}
	called := false
	err = dir.UpdateAtomic("state", 10, func([]byte, bool) ([]byte, error) { called = true; return []byte("bad"), nil })
	if err == nil || called {
		t.Fatalf("accepted unavailable parent: %v", err)
	}
}

func TestUpdateAtomicUncertainCommit(t *testing.T) {
	dir, err := OpenDirectory(privateTestDirectory(t))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := dir.WriteAtomic("state", []byte("old")); err != nil {
		t.Fatal(err)
	}
	checks := 0
	dir.guard = func(*Directory) error {
		checks++
		if checks == 5 {
			return fmt.Errorf("post-rename failure")
		}
		return nil
	}
	err = dir.UpdateAtomic("state", 10, func([]byte, bool) ([]byte, error) { return []byte("new"), nil })
	if !errors.Is(err, ErrWriteUncertain) {
		t.Fatalf("expected uncertain commit, got %v (checks %d)", err, checks)
	}
	dir.guard = nil
	if got, err := dir.Read("state", 10); err != nil || string(got) != "new" {
		t.Fatalf("reconcile %q: %v", got, err)
	}
}
