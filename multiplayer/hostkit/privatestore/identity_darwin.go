package privatestore

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func directoryIdentity(f *os.File) (instanceIdentity, error) {
	var filesystem unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &filesystem); err != nil {
		return instanceIdentity{}, fmt.Errorf("%w: %v", ErrInstanceIdentityUnavailable, err)
	}
	name := strings.TrimRight(string(filesystem.Fstypename[:]), "\x00")
	if filesystem.Flags&unix.MNT_LOCAL == 0 || (name != "apfs" && name != "hfs") {
		return instanceIdentity{}, ErrInstanceIdentityUnavailable
	}
	var stat unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &stat); err != nil {
		return instanceIdentity{}, fmt.Errorf("%w: %v", ErrInstanceIdentityUnavailable, err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFDIR || stat.Ino == 0 || stat.Btim.Sec <= 0 || stat.Btim.Nsec < 0 || stat.Btim.Nsec >= 1e9 {
		return instanceIdentity{}, ErrInstanceIdentityUnavailable
	}
	return instanceIdentity{Device: uint64(uint32(stat.Dev)), Inode: stat.Ino, BirthSeconds: stat.Btim.Sec, BirthNanoseconds: uint32(stat.Btim.Nsec), Generation: stat.Gen}, nil
}
