//go:build linux

package privatestore

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLegacyServiceLockRejectsACL(t *testing.T) {
	dir, path := serviceLockFixture(t)
	lease, err := OpenLegacyServiceLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	acl := make([]byte, 4+5*8)
	binary.LittleEndian.PutUint32(acl, 2)
	for i, entry := range []struct {
		tag, perm uint16
		id        uint32
	}{{1, 6, ^uint32(0)}, {2, 4, 65534}, {4, 0, ^uint32(0)}, {16, 0, ^uint32(0)}, {32, 0, ^uint32(0)}} {
		offset := 4 + i*8
		binary.LittleEndian.PutUint16(acl[offset:], entry.tag)
		binary.LittleEndian.PutUint16(acl[offset+2:], entry.perm)
		binary.LittleEndian.PutUint32(acl[offset+4:], entry.id)
	}
	if err := unix.Setxattr(path, "system.posix_acl_access", acl, 0); err != nil {
		t.Skipf("cannot install ACL: %v", err)
	}
	if err := lease.Validate(); err == nil {
		t.Fatal("accepted granted ACL on held lock")
	}
	if other, err := OpenLegacyServiceLock(dir); err == nil {
		_ = other.Close()
		t.Fatal("accepted granted ACL at open")
	}
}

func TestLegacyServiceLockDetectsBindMount(t *testing.T) {
	dir, _ := serviceLockFixture(t)
	lease, err := OpenLegacyServiceLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := unix.Mount(dir, dir, "", unix.MS_BIND, ""); err != nil {
		t.Skipf("bind mount unavailable: %v", err)
	}
	t.Cleanup(func() { _ = unix.Unmount(dir, 0) })
	if err := lease.Validate(); err == nil {
		t.Fatal("accepted bind mount over held directory")
	}
}

func TestLegacyServiceLockDetectsFileBindMount(t *testing.T) {
	dir, path := serviceLockFixture(t)
	lease, err := OpenLegacyServiceLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := unix.Mount(path, path, "", unix.MS_BIND, ""); err != nil {
		t.Skipf("file bind mount unavailable: %v", err)
	}
	t.Cleanup(func() { _ = unix.Unmount(path, 0) })
	if err := lease.Validate(); err == nil {
		t.Fatal("accepted bind mount over held lock")
	}
}

func TestLegacyServiceLockRejectsOverlayFilesystem(t *testing.T) {
	var fs unix.Statfs_t
	if err := unix.Statfs("/", &fs); err != nil {
		t.Fatal(err)
	}
	if uint64(fs.Type) != unix.OVERLAYFS_SUPER_MAGIC {
		t.Skip("root is not overlay")
	}
	dir, err := os.MkdirTemp("", "commander-overlay-lock-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "service.lock"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	lease, err := OpenLegacyServiceLock(dir)
	if lease != nil {
		_ = lease.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "filesystem ACL semantics are unsupported") {
		t.Fatalf("overlay not rejected: %v", err)
	}
}
