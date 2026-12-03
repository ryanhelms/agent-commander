package privatestore

import (
	"encoding/binary"
	"errors"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// checkACL reads ATTR_CMN_EXTENDED_SECURITY from the open file.
// Deny-only ACLs cannot grant access beyond mode bits and are common on macOS
// home-directory ancestors. Reject all grants and unknown formats. Volumes
// with ownership checks disabled are unavailable because mode and ACL checks
// cannot establish protection there, including for legacy reads.
func checkACL(file *os.File) error {
	var filesystem unix.Statfs_t
	if err := unix.Fstatfs(int(file.Fd()), &filesystem); err != nil {
		return err
	}
	if !privateFilesystemSupported(filesystem) {
		return errors.New("private store filesystem ACL semantics are unsupported")
	}
	attributes := struct {
		BitmapCount                           uint16
		Reserved                              uint16
		Common, Volume, Directory, File, Fork uint32
	}{BitmapCount: 5, Common: 0x00400000}
	var data [4096]byte
	_, _, errno := syscall.Syscall6(syscall.SYS_FGETATTRLIST, file.Fd(), uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 0, 0)
	if errno != 0 {
		return errno
	}
	length := int(binary.NativeEndian.Uint32(data[:4]))
	if length < 12 || length > len(data) {
		return errors.New("cannot validate credential ACL")
	}
	offset := 4 + int(int32(binary.NativeEndian.Uint32(data[4:8])))
	size := int(binary.NativeEndian.Uint32(data[8:12]))
	if size == 0 {
		return nil
	}
	if offset < 12 || size < 44 || offset > length || size > length-offset {
		return errors.New("cannot validate credential ACL")
	}
	security := data[offset : offset+size]
	if binary.NativeEndian.Uint32(security[:4]) != 0x012cc16d {
		return errors.New("cannot validate credential ACL")
	}
	count := binary.NativeEndian.Uint32(security[36:40])
	if count == ^uint32(0) { // KAUTH_FILESEC_NOACL
		return nil
	}
	const headerSize, entrySize = 44, 24
	if count > uint32((len(security)-headerSize)/entrySize) {
		return errors.New("cannot validate credential ACL")
	}
	for i := uint32(0); i < count; i++ {
		offset := headerSize + int(i)*entrySize
		flags := binary.NativeEndian.Uint32(security[offset+16 : offset+20])
		if flags&0xf != 2 || flags & ^uint32(0x1ff) != 0 { // deny with known inheritance flags
			return errors.New("private store object has an access-granting or unknown ACL")
		}
	}
	return nil
}
