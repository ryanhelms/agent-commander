package privatestore

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLegacyNestedRejectsBindMount(t *testing.T) {
	root, source := nestedFixture(t)
	other := filepath.Join(root, "other")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "user", "receipts")
	if err := unix.Mount(other, target, "", unix.MS_BIND, ""); err != nil {
		t.Skipf("bind mount unavailable: %v", err)
	}
	t.Cleanup(func() { _ = unix.Unmount(target, 0) })
	if _, _, err := source.ListNested([]string{"user", "receipts"}, 10); !errors.Is(err, ErrInstanceIdentityUnavailable) {
		t.Fatalf("accepted bind mount: %v", err)
	}
}

func TestLegacyNestedRejectsACL(t *testing.T) {
	root, source := nestedFixture(t)
	path := filepath.Join(root, "user", "receipts", "receipt.json")
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	acl := make([]byte, 4+5*8)
	binary.LittleEndian.PutUint32(acl, 2)
	for i, entry := range []struct {
		tag, perm uint16
		id        uint32
	}{
		{1, 6, ^uint32(0)}, {2, 4, 65534}, {4, 0, ^uint32(0)}, {16, 0, ^uint32(0)}, {32, 0, ^uint32(0)},
	} {
		offset := 4 + i*8
		binary.LittleEndian.PutUint16(acl[offset:], entry.tag)
		binary.LittleEndian.PutUint16(acl[offset+2:], entry.perm)
		binary.LittleEndian.PutUint32(acl[offset+4:], entry.id)
	}
	if err := unix.Setxattr(path, "system.posix_acl_access", acl, 0); err != nil {
		t.Skipf("cannot install ACL: %v", err)
	}
	if _, _, err := source.ReadNestedEntry([]string{"user", "receipts"}, "receipt.json", 100); err == nil {
		t.Fatal("accepted file ACL")
	}
}
