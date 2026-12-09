//go:build darwin

package privatestore

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestLegacyServiceLockRejectsGrantedACL(t *testing.T) {
	dir, path := serviceLockFixture(t)
	lease, err := OpenLegacyServiceLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if out, err := exec.Command("/bin/chmod", "+a", "everyone allow read", path).CombinedOutput(); err != nil {
		t.Fatalf("set ACL: %v: %s", err, out)
	}
	if err := lease.Validate(); err == nil {
		t.Fatal("accepted granted ACL on held lock")
	}
	if other, err := OpenLegacyServiceLock(dir); err == nil {
		_ = other.Close()
		t.Fatal("accepted granted ACL at open")
	}
}

func TestLegacyServiceLockCaseAliasContends(t *testing.T) {
	dir, _ := serviceLockFixture(t)
	alias := strings.ToUpper(dir)
	a, errA := os.Stat(dir)
	b, errB := os.Stat(alias)
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Skip("filesystem does not resolve this case alias")
	}
	lease, err := OpenLegacyServiceLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if second, err := OpenLegacyServiceLock(alias); !errors.Is(err, ErrStoreBusy) {
		if second != nil {
			_ = second.Close()
		}
		t.Fatalf("case alias did not contend: %v", err)
	}
}
