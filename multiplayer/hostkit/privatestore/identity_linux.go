package privatestore

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

func directoryIdentity(f *os.File) (instanceIdentity, error) {
	var filesystem unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &filesystem); err != nil {
		return instanceIdentity{}, fmt.Errorf("%w: %v", ErrInstanceIdentityUnavailable, err)
	}
	// Ext4 is the currently verified persistent Linux identity source. Overlay,
	// tmpfs, network and other filesystems need independent guarantees.
	if uint64(filesystem.Type) != unix.EXT4_SUPER_MAGIC {
		return instanceIdentity{}, ErrInstanceIdentityUnavailable
	}
	var stat unix.Statx_t
	if err := unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BASIC_STATS|unix.STATX_BTIME, &stat); err != nil {
		return instanceIdentity{}, fmt.Errorf("%w: %v", ErrInstanceIdentityUnavailable, err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFDIR || stat.Mask&(unix.STATX_BTIME|unix.STATX_INO) != unix.STATX_BTIME|unix.STATX_INO || stat.Ino == 0 || stat.Btime.Sec <= 0 || stat.Btime.Nsec >= 1e9 {
		return instanceIdentity{}, ErrInstanceIdentityUnavailable
	}
	// FS_IOC_GETVERSION obtains the inode generation, guarding against reuse.
	request := uint(2<<30 | uint(unsafe.Sizeof(uintptr(0)))<<16 | uint('v')<<8 | 1)
	generation, err := unix.IoctlGetInt(int(f.Fd()), request)
	if err != nil {
		return instanceIdentity{}, fmt.Errorf("%w: %v", ErrInstanceIdentityUnavailable, err)
	}
	return instanceIdentity{Device: uint64(stat.Dev_major)<<32 | uint64(stat.Dev_minor), Inode: stat.Ino, BirthSeconds: stat.Btime.Sec, BirthNanoseconds: stat.Btime.Nsec, Generation: uint32(generation)}, nil
}
