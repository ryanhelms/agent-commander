package privatestore

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestDirectoryIdentityRejectsTmpfs(t *testing.T) {
	f, err := os.Open("/dev/shm")
	if err != nil {
		t.Skip("tmpfs unavailable")
	}
	defer f.Close()
	var fs unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &fs); err != nil || uint64(fs.Type) != unix.TMPFS_MAGIC {
		t.Skip("/dev/shm is not tmpfs")
	}
	if _, err := directoryIdentity(f); !errors.Is(err, ErrInstanceIdentityUnavailable) {
		t.Fatalf("accepted ephemeral filesystem: %v", err)
	}
}
