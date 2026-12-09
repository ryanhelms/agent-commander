package privatestore

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// Reject access and inherited default ACLs. A filesystem that cannot report
// its ACLs fails closed.
func checkACL(file *os.File) error {
	var filesystem unix.Statfs_t
	if err := unix.Fstatfs(int(file.Fd()), &filesystem); err != nil {
		return err
	}
	switch uint64(filesystem.Type) {
	case unix.EXT4_SUPER_MAGIC, unix.XFS_SUPER_MAGIC, unix.BTRFS_SUPER_MAGIC, unix.TMPFS_MAGIC:
	default:
		return errors.New("private store filesystem ACL semantics are unsupported")
	}
	for _, name := range []string{"system.posix_acl_access", "system.posix_acl_default"} {
		_, err := unix.Fgetxattr(int(file.Fd()), name, nil)
		if errors.Is(err, unix.ENODATA) {
			continue
		}
		if err != nil {
			return err
		}
		return errors.New("private store object has an ACL")
	}
	return nil
}
