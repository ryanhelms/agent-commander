//go:build darwin

package privatestore

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func mountIdentity(f *os.File) (string, error) {
	var st unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &st); err != nil {
		return "", fmt.Errorf("%w: mount identity: %v", ErrInstanceIdentityUnavailable, err)
	}
	name := strings.TrimRight(string(st.Mntonname[:]), "\x00")
	if name == "" {
		return "", ErrInstanceIdentityUnavailable
	}
	return fmt.Sprintf("%v:%s", st.Fsid, name), nil
}
