package privatestore

import (
	"strings"

	"golang.org/x/sys/unix"
)

// privateFilesystemSupported checks only the filesystem properties needed by
// the existing mode, ACL and identity checks. It is not a placement, mount
// provenance, isolation or authorization check. Ownership-disabled volumes
// are unavailable even when the reported owner and mode appear restrictive.
func privateFilesystemSupported(filesystem unix.Statfs_t) bool {
	name := strings.TrimRight(string(filesystem.Fstypename[:]), "\x00")
	return filesystem.Flags&unix.MNT_LOCAL != 0 &&
		filesystem.Flags&unix.MNT_IGNORE_OWNERSHIP == 0 &&
		(name == "apfs" || name == "hfs")
}
