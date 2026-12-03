//go:build darwin

package privatestore

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/unix"
)

// These constants are documented by the installed getattrlist(2) manual and
// sys/attr.h, which places this interface under __APPLE_API_UNSTABLE. This is
// a read-only probe, not a repository placement or authorization primitive.
const (
	probeReturnedAttrs     = 0x80000000
	probeNoFirmlinkPathBit = 0x00000020
	probeExtendedAttrs     = 0x00000020
)

func parseProbeNoFirmlinkPath(data []byte) (string, error) {
	if len(data) < 32 {
		return "", errors.New("short attribute result")
	}
	length := int(binary.NativeEndian.Uint32(data[:4]))
	if length < 32 || length > len(data) || binary.NativeEndian.Uint32(data[20:24])&probeNoFirmlinkPathBit == 0 {
		return "", errors.New("missing or invalid attribute result")
	}
	const reference = 24
	offset := int64(int32(binary.NativeEndian.Uint32(data[reference : reference+4])))
	size := int64(binary.NativeEndian.Uint32(data[reference+4 : reference+8]))
	start := int64(reference) + offset
	if offset < 8 || size < 2 || start < 32 || start > int64(length) || size > int64(length)-start {
		return "", errors.New("invalid attribute reference")
	}
	raw := data[start : start+size]
	if raw[len(raw)-1] != 0 || bytes.IndexByte(raw[:len(raw)-1], 0) >= 0 || !utf8.Valid(raw[:len(raw)-1]) {
		return "", errors.New("invalid attribute path")
	}
	path := string(raw[:len(raw)-1])
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errors.New("invalid attribute path")
	}
	return path, nil
}

func probeNoFirmlinkPath(file *os.File) (string, error) {
	attributes := struct {
		BitmapCount                           uint16
		Reserved                              uint16
		Common, Volume, Directory, File, Fork uint32
	}{BitmapCount: 5, Common: probeReturnedAttrs, Fork: probeNoFirmlinkPathBit}
	var data [4096]byte
	_, _, errno := syscall.Syscall6(syscall.SYS_FGETATTRLIST, file.Fd(), uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), probeExtendedAttrs, 0)
	if errno != 0 {
		return "", errno
	}
	return parseProbeNoFirmlinkPath(data[:])
}

func TestParseBrokerNoFirmlinkProbeInMemory(t *testing.T) {
	data := make([]byte, 64)
	binary.NativeEndian.PutUint32(data[:4], 38)
	binary.NativeEndian.PutUint32(data[20:24], probeNoFirmlinkPathBit)
	binary.NativeEndian.PutUint32(data[24:28], 8)
	binary.NativeEndian.PutUint32(data[28:32], 6)
	copy(data[32:38], []byte{'/', 't', 'e', 's', 't', 0})
	if path, err := parseProbeNoFirmlinkPath(data); err != nil || path != "/test" {
		t.Fatal("valid synthetic result was rejected")
	}
	for _, mutate := range []func([]byte){
		func(b []byte) { binary.NativeEndian.PutUint32(b[:4], 31) },
		func(b []byte) { binary.NativeEndian.PutUint32(b[20:24], 0) },
		func(b []byte) { binary.NativeEndian.PutUint32(b[24:28], ^uint32(0)) },
		func(b []byte) { binary.NativeEndian.PutUint32(b[28:32], 100) },
		func(b []byte) { b[37] = 'x' },
		func(b []byte) { b[33] = 0xff },
	} {
		bad := bytes.Clone(data)
		mutate(bad)
		if _, err := parseProbeNoFirmlinkPath(bad); err == nil {
			t.Fatal("malformed synthetic result was accepted")
		}
	}
}

// Reads only two known system directory aliases and closes its own descriptors.
// No success here proves all firmlink aliases, mounts, hardlinks, checkout
// inventory, safe placement or authority. The test prints no returned path.
func TestBrokerNoFirmlinkPathSystemReadOnly(t *testing.T) {
	open := func(path string) *os.File {
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil
		}
		return os.NewFile(uintptr(fd), "system-directory")
	}
	visible := open("/private/tmp")
	physical := open("/System/Volumes/Data/private/tmp")
	if visible != nil {
		defer visible.Close()
	}
	if physical != nil {
		defer physical.Close()
	}
	if visible == nil || physical == nil {
		t.Skip("known system directory aliases are unavailable")
	}
	a, errA := visible.Stat()
	b, errB := physical.Stat()
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Skip("known system paths are not observed as aliases")
	}
	first, errA := probeNoFirmlinkPath(visible)
	second, errB := probeNoFirmlinkPath(physical)
	unavailable := func(err error) bool {
		return errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EINVAL) ||
			errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES)
	}
	if unavailable(errA) || unavailable(errB) {
		t.Skip("no-firmlink path attribute is unavailable")
	}
	if errA != nil || errB != nil {
		t.Fatal("no-firmlink attribute was malformed or could not be read")
	}
	firstInfo, errA := os.Stat(first)
	secondInfo, errB := os.Stat(second)
	if errA != nil || errB != nil || !os.SameFile(a, firstInfo) || !os.SameFile(a, secondInfo) {
		t.Fatal("returned paths did not resolve to the held object")
	}
	t.Logf("held identities and returned-path identities match; returned spellings equal: %v", first == second)
}
