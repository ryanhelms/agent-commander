//go:build darwin || linux

package privatestore

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// comparableMountTopology refuses detected mount transitions below the last
// shared held directory. A mount can hide its root's physical parent, so an
// inode-only comparison cannot prove those paths disjoint. This rule refuses
// some disjoint paths as well; platform mount identities do not establish
// that every alias or transition can be detected.
func comparableMountTopology(a, b []*os.File) error {
	if len(a) == 0 || len(b) == 0 {
		return ErrInstanceIdentityUnavailable
	}
	type entry struct {
		info  os.FileInfo
		mount string
	}
	read := func(files []*os.File) ([]entry, error) {
		out := make([]entry, 0, len(files))
		for _, f := range files {
			info, err := f.Stat()
			if err != nil {
				return nil, err
			}
			mount, err := mountIdentity(f)
			if err != nil {
				return nil, err
			}
			out = append(out, entry{info, mount})
		}
		return out, nil
	}
	x, err := read(a)
	if err != nil {
		return err
	}
	y, err := read(b)
	if err != nil {
		return err
	}
	lastA, lastB := -1, -1
	for i := range x {
		for j := range y {
			if x[i].mount == y[j].mount && os.SameFile(x[i].info, y[j].info) && i+j > lastA+lastB {
				lastA, lastB = i, j
			}
		}
	}
	if lastA < 0 {
		return ErrInstanceIdentityUnavailable
	}
	common := x[lastA].mount
	for _, e := range x[lastA:] {
		if e.mount != common {
			return ErrInstanceIdentityUnavailable
		}
	}
	for _, e := range y[lastB:] {
		if e.mount != common {
			return ErrInstanceIdentityUnavailable
		}
	}
	return nil
}

// openTopologyPath holds the resolved directory and each of its ancestors
// without following a symlink. The caller closes all returned handles.
func openTopologyPath(path string) ([]*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ErrInstanceIdentityUnavailable
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	files := []*os.File{os.NewFile(uintptr(fd), "/")}
	if path == "/" {
		return files, nil
	}
	for _, component := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		fd, err = unix.Openat(int(files[len(files)-1].Fd()), component, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			closeTopologyPath(files)
			return nil, fmt.Errorf("open checkout ancestry: %w", err)
		}
		files = append(files, os.NewFile(uintptr(fd), component))
	}
	return files, nil
}

func closeTopologyPath(files []*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}
