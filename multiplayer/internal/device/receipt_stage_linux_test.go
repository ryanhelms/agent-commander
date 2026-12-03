package device

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestReceiptStageRejectsGrantedACL(t *testing.T) {
	a, store, _, _ := policyStageFixture(t)
	ledger := filepath.Join(a.cfg.Dir, key(a.creds.Session.User), "device-action-receipts")
	if err := os.MkdirAll(ledger, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(ledger, "prior.json")
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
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
	if err := a.StageCurrentActionReceipts(context.Background(), store); err == nil {
		t.Fatal("accepted receipt ACL")
	}
}
