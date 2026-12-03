//go:build linux

package privatestore

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// mountIdentity identifies the mount through which the held descriptor was
// opened, including bind mounts on the same device. Missing mount IDs cannot
// establish disjointness and are therefore unavailable.
func mountIdentity(f *os.File) (string, error) {
	var st unix.Statx_t
	if err := unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, &st); err != nil {
		return "", fmt.Errorf("%w: mount identity: %v", ErrInstanceIdentityUnavailable, err)
	}
	if st.Mask&unix.STATX_MNT_ID == 0 || st.Mnt_id == 0 {
		return "", ErrInstanceIdentityUnavailable
	}
	return fmt.Sprint(st.Mnt_id), nil
}
