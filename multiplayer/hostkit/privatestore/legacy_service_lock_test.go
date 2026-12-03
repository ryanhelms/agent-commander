//go:build darwin || linux

package privatestore

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func serviceLockFixture(t *testing.T) (string, string) {
	t.Helper()
	dir := privateTestDirectory(t)
	path := filepath.Join(dir, "service.lock")
	if err := os.WriteFile(path, []byte("existing fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

func TestLegacyServiceLockSubprocess(t *testing.T) {
	if dir := os.Getenv("COMMANDER_LEGACY_LOCK_CHILD"); dir != "" {
		mode := os.Getenv("COMMANDER_LEGACY_LOCK_MODE")
		switch mode {
		case "legacy_busy", "legacy_hold", "legacy_free":
			f, err := os.OpenFile(filepath.Join(dir, "service.lock"), os.O_RDWR|unix.O_NOFOLLOW, 0600)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
			if mode == "legacy_busy" {
				if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
					t.Fatalf("legacy lock not busy: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("legacy lock unavailable: %v", err)
			}
			if mode == "legacy_hold" {
				fmt.Println("READY")
				time.Sleep(60 * time.Second)
			}
		case "lease_busy", "lease_free", "lease_hold":
			lease, err := OpenLegacyServiceLock(dir)
			if mode == "lease_busy" {
				if !errors.Is(err, ErrStoreBusy) {
					if lease != nil {
						_ = lease.Close()
					}
					t.Fatalf("lease not busy: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			if mode == "lease_hold" {
				fmt.Println("READY")
				time.Sleep(60 * time.Second)
			}
		default:
			t.Fatalf("unknown child mode %q", mode)
		}
		return
	}
	run := func(dir, mode string) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestLegacyServiceLockSubprocess$")
		cmd.Env = append(os.Environ(), "COMMANDER_LEGACY_LOCK_CHILD="+dir, "COMMANDER_LEGACY_LOCK_MODE="+mode)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", mode, err, out)
		}
	}
	start := func(dir, mode string) *exec.Cmd {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestLegacyServiceLockSubprocess$")
		cmd.Env = append(os.Environ(), "COMMANDER_LEGACY_LOCK_CHILD="+dir, "COMMANDER_LEGACY_LOCK_MODE="+mode)
		pipe, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		ready := make(chan string, 1)
		go func() { line, _ := bufio.NewReader(pipe).ReadString('\n'); ready <- line }()
		select {
		case line := <-ready:
			if strings.TrimSpace(line) != "READY" {
				t.Fatalf("%s did not acquire: %q", mode, line)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s timed out", mode)
		}
		return cmd
	}
	dir, _ := serviceLockFixture(t)
	lease, err := OpenLegacyServiceLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	run(dir, "legacy_busy")
	run(dir, "lease_busy")
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	run(dir, "legacy_free")
	child := start(dir, "legacy_hold")
	run(dir, "lease_busy")
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	run(dir, "lease_free")
	child = start(dir, "lease_hold")
	run(dir, "legacy_busy")
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	run(dir, "legacy_free")
}

func TestLegacyServiceLockNoCreationAndClose(t *testing.T) {
	dir := privateTestDirectory(t)
	if lease, err := OpenLegacyServiceLock(dir); !errors.Is(err, os.ErrNotExist) {
		if lease != nil {
			_ = lease.Close()
		}
		t.Fatalf("missing lock: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("created files: %v %v", entries, err)
	}
	path := filepath.Join(dir, "service.lock")
	if err := os.WriteFile(path, []byte("existing fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	lease, err := OpenLegacyServiceLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	if err := lease.Validate(); err == nil {
		t.Fatal("validated closed lease")
	}
	if err := lease.Close(); err == nil {
		t.Fatal("closed lease twice")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "existing fixture" {
		t.Fatalf("modified lock: %q %v", data, err)
	}
}

func TestLegacyServiceLockRejectsUnsafeEntries(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "directory", "fifo", "file-mode", "directory-mode", "ancestor-symlink"} {
		t.Run(kind, func(t *testing.T) {
			dir, path := serviceLockFixture(t)
			switch kind {
			case "symlink":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("elsewhere", path); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(path, filepath.Join(dir, "other")); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := unix.Mkfifo(path, 0600); err != nil {
					t.Fatal(err)
				}
			case "file-mode":
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			case "directory-mode":
				if err := os.Chmod(dir, 0777); err != nil {
					t.Fatal(err)
				}
			case "ancestor-symlink":
				alias := dir + "-alias"
				if err := os.Symlink(dir, alias); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Remove(alias) })
				dir = alias
			}
			if lease, err := OpenLegacyServiceLock(dir); err == nil {
				_ = lease.Close()
				t.Fatalf("accepted %s", kind)
			}
		})
	}
}

func TestLegacyServiceLockDetectsReplacementAndCannotFenceIt(t *testing.T) {
	dir, path := serviceLockFixture(t)
	lease, err := OpenLegacyServiceLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := lease.Validate(); err == nil {
		t.Fatal("accepted replaced inode")
	}
	// A cooperating old binary opens the replacement inode and obtains its
	// flock. The old held inode cannot prevent it; Validate only detects it.
	cmd := exec.Command(os.Args[0], "-test.run=^TestLegacyServiceLockSubprocess$")
	cmd.Env = append(os.Environ(), "COMMANDER_LEGACY_LOCK_CHILD="+dir, "COMMANDER_LEGACY_LOCK_MODE=legacy_free")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("replacement inode unexpectedly fenced: %v: %s", err, out)
	}
}

func TestLegacyServiceLockDetectsPathAndProtectionChanges(t *testing.T) {
	for _, kind := range []string{"unlink", "symlink", "hardlink", "file-mode", "directory-mode", "ancestor-rename"} {
		t.Run(kind, func(t *testing.T) {
			dir, path := serviceLockFixture(t)
			lease, err := OpenLegacyServiceLock(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			switch kind {
			case "unlink":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("service.lock.old", path); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(path, filepath.Join(dir, "other")); err != nil {
					t.Fatal(err)
				}
			case "file-mode":
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			case "directory-mode":
				if err := os.Chmod(dir, 0777); err != nil {
					t.Fatal(err)
				}
			case "ancestor-rename":
				if err := os.Rename(dir, dir+".old"); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.RemoveAll(dir + ".old") })
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := lease.Validate(); err == nil {
				t.Fatalf("accepted %s after acquisition", kind)
			}
		})
	}
}

func TestLegacyServiceLockDetectsUnsafeAncestor(t *testing.T) {
	parent := privateTestDirectory(t)
	state := filepath.Join(parent, "state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "service.lock"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	lease, err := OpenLegacyServiceLock(state)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := os.Chmod(parent, 0777); err != nil {
		t.Fatal(err)
	}
	if err := lease.Validate(); err == nil {
		t.Fatal("accepted unsafe ancestor")
	}
}
