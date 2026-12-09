//go:build linux

package provider

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// openGatewaySocketDir pins a private Linux tmpfs directory under /tmp. The
// caller's container must isolate each worker from untrusted same-UID peers.
func openGatewaySocketDir(socket string) (*os.File, string, error) {
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket || len(socket) >= 108 {
		return nil, "", errors.New("gateway socket must be a clean absolute Unix socket path")
	}
	dir := filepath.Dir(socket)
	if filepath.Dir(dir) != "/tmp" || os.Getuid() == 0 || os.Geteuid() != os.Getuid() {
		return nil, "", errors.New("gateway requires a non-root user and a private directory directly under /tmp")
	}
	noNewPrivileges, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	if err != nil || noNewPrivileges != 1 {
		return nil, "", errors.New("gateway requires no-new-privileges")
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	capabilities := [2]unix.CapUserData{}
	if err := unix.Capget(&header, &capabilities[0]); err != nil {
		return nil, "", err
	}
	for _, cap := range capabilities {
		if cap.Effective != 0 || cap.Permitted != 0 || cap.Inheritable != 0 {
			return nil, "", errors.New("gateway requires all process capabilities dropped")
		}
	}
	how := &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS}
	tmpFD, err := unix.Openat2(unix.AT_FDCWD, "/tmp", how)
	if err != nil {
		return nil, "", fmt.Errorf("open gateway temporary root: %w", err)
	}
	defer unix.Close(tmpFD)
	var tmpStat unix.Stat_t
	var fs unix.Statfs_t
	if err := unix.Fstat(tmpFD, &tmpStat); err != nil {
		return nil, "", err
	}
	if err := unix.Fstatfs(tmpFD, &fs); err != nil {
		return nil, "", err
	}
	if tmpStat.Uid != 0 || tmpStat.Mode&unix.S_ISVTX == 0 || fs.Type != unix.TMPFS_MAGIC {
		return nil, "", errors.New("gateway requires a root-owned sticky tmpfs at /tmp")
	}
	how.Resolve |= unix.RESOLVE_BENEATH
	fd, err := unix.Openat2(tmpFD, filepath.Base(dir), how)
	if err != nil {
		return nil, "", fmt.Errorf("open gateway socket directory: %w", err)
	}
	file := os.NewFile(uintptr(fd), dir)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		file.Close()
		return nil, "", err
	}
	if err := unix.Fstatfs(fd, &fs); err != nil {
		file.Close()
		return nil, "", err
	}
	if stat.Uid != uint32(os.Getuid()) || stat.Mode&0077 != 0 || fs.Type != unix.TMPFS_MAGIC {
		file.Close()
		return nil, "", errors.New("gateway socket directory must be a user-owned private tmpfs directory")
	}
	for _, name := range []string{"system.posix_acl_access", "system.posix_acl_default"} {
		size, err := unix.Fgetxattr(fd, name, nil)
		if err == nil && size != 0 {
			file.Close()
			return nil, "", errors.New("gateway socket directory must not have an ACL")
		}
		if err != nil && !errors.Is(err, unix.ENODATA) && !errors.Is(err, unix.ENOTSUP) {
			file.Close()
			return nil, "", fmt.Errorf("check gateway socket directory ACL: %w", err)
		}
	}
	var procFS unix.Statfs_t
	if err := unix.Statfs("/proc", &procFS); err != nil || procFS.Type != unix.PROC_SUPER_MAGIC {
		file.Close()
		return nil, "", errors.New("gateway requires procfs for descriptor-anchored socket creation")
	}
	anchored := fmt.Sprintf("/proc/self/fd/%d/%s", fd, filepath.Base(socket))
	return file, anchored, nil
}
