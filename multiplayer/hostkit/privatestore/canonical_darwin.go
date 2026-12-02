package privatestore

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// F_GETPATH asks the filesystem for the opened directory's spelling, including
// its case on case-insensitive APFS. Verify it still refers to the same inode.
func canonicalDirectoryPath(path string, expected os.FileInfo) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(expected, opened) {
		return "", errors.New("service state directory changed")
	}
	var buf [1024]byte // Darwin MAXPATHLEN
	_, _, errno := unix.Syscall(unix.SYS_FCNTL, f.Fd(), unix.F_GETPATH, uintptr(unsafe.Pointer(&buf[0])))
	if errno != 0 {
		return "", errno
	}
	path = strings.TrimRight(string(buf[:]), "\x00")
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errors.New("invalid canonical directory path")
	}
	current, err := os.Stat(path)
	if err != nil || !os.SameFile(opened, current) {
		return "", errors.New("canonical directory changed")
	}
	return path, nil
}
