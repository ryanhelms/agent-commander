package privatestore

import (
	"encoding/binary"
	"testing"

	"golang.org/x/sys/unix"
)

func TestDirectoryRejectsDefaultACL(t *testing.T) {
	dir := privateTestDirectory(t)
	acl := make([]byte, 4+5*8)
	binary.LittleEndian.PutUint32(acl, 2)
	for i, entry := range []struct {
		tag, perm uint16
		id        uint32
	}{
		{1, 7, ^uint32(0)}, {2, 4, 65534}, {4, 0, ^uint32(0)},
		{16, 4, ^uint32(0)}, {32, 0, ^uint32(0)},
	} {
		offset := 4 + i*8
		binary.LittleEndian.PutUint16(acl[offset:], entry.tag)
		binary.LittleEndian.PutUint16(acl[offset+2:], entry.perm)
		binary.LittleEndian.PutUint32(acl[offset+4:], entry.id)
	}
	if err := unix.Setxattr(dir, "system.posix_acl_default", acl, 0); err != nil {
		t.Skipf("cannot install default ACL: %v", err)
	}
	if store, err := OpenDirectory(dir); err == nil {
		store.Close()
		t.Fatal("accepted directory with default ACL")
	}
}
