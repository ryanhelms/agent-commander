//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
func TestReadRejectsSpecialAndSymlinkInputs(t *testing.T) {
	dir := realTempDir(t)
	regular := filepath.Join(dir, "regular")
	if err := os.WriteFile(regular, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(dir, "parent")
	if err := os.Symlink(dir, parent); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fifo, link, filepath.Join(parent, "regular"), dir, "/dev/null", filepath.Join(dir, "..", "other")} {
		t.Run(path, func(t *testing.T) {
			done := make(chan error, 1)
			go func() { _, err := read(path); done <- err }()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("accepted unsafe path")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("read blocked")
			}
		})
	}
	b, err := read(regular)
	if err != nil || string(b) != "data" {
		t.Fatalf("regular file: %q %v", b, err)
	}
}
func TestOpenRegularAtRejectsPathReplacement(t *testing.T) {
	dir := realTempDir(t)
	name := "input"
	path := filepath.Join(dir, name)
	d, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(d)
	for _, kind := range []string{"regular", "fifo", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			_ = os.Remove(path)
			if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			var before unix.Stat_t
			if err := unix.Fstatat(d, name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				t.Fatal(err)
			}
			// Keep the original inode alive so the replacement cannot reuse its number.
			old := filepath.Join(dir, "old")
			_ = os.Remove(old)
			if err := os.Rename(path, old); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "regular":
				err = os.WriteFile(path, []byte("replacement"), 0600)
			case "fifo":
				err = unix.Mkfifo(path, 0600)
			case "symlink":
				err = os.Symlink(old, path)
			}
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				fd, err := openRegularAt(d, name, before)
				if err == nil {
					unix.Close(fd)
				}
				done <- err
			}()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("accepted replaced path")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("replacement blocked")
			}
		})
	}
}
func TestOpenedDescriptorSurvivesPathReplacement(t *testing.T) {
	dir := realTempDir(t)
	path := filepath.Join(dir, "input")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := openInput(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Rename(path, filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 8)
	n, err := f.Read(b)
	if err != nil || string(b[:n]) != "original" {
		t.Fatalf("descriptor changed: %q %v", b[:n], err)
	}
}

func TestReadRejectsOversizedRegularFile(t *testing.T) {
	dir := realTempDir(t)
	path := filepath.Join(dir, "oversized")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate((8 << 20) + 1); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := read(path); err == nil {
		t.Fatal("accepted oversized input")
	}
}
