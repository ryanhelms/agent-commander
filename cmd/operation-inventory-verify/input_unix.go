//go:build darwin || linux

package main

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// openInput refuses symlinks at every path component. Directory descriptors
// pin each traversed directory; the final descriptor is checked before use.
// These checks are not a security boundary against a same-user process which
// can mutate an already opened regular file or the filesystem namespace.
func openInput(path string) (*os.File, error) {
	if path == "" || strings.HasSuffix(path, "/") {
		return nil, fmt.Errorf("input must name a regular file")
	}
	start := "."
	if strings.HasPrefix(path, "/") {
		start = "/"
	}
	var parts []string
	for _, part := range strings.Split(path, "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			return nil, fmt.Errorf("parent path components are not supported")
		default:
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("input must name a regular file")
	}
	dir, err := unix.Open(start, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { unix.Close(dir) }()
	for _, part := range parts[:len(parts)-1] {
		next, err := unix.Openat(dir, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
		if err != nil {
			return nil, fmt.Errorf("open input directory: %w", err)
		}
		unix.Close(dir)
		dir = next
	}
	name := parts[len(parts)-1]
	var before unix.Stat_t
	if err := unix.Fstatat(dir, name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, err
	}
	if before.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, fmt.Errorf("input is not a regular file")
	}
	fd, err := openRegularAt(dir, name, before)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// The pre-open stat avoids opening ordinary special files. O_NONBLOCK covers
// a FIFO substituted after that check; identity and type are rechecked on the
// descriptor. Device behavior under a malicious race is OS-specific.
func openRegularAt(dir int, name string, before unix.Stat_t) (int, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return -1, err
	}
	var after unix.Stat_t
	if err = unix.Fstat(fd, &after); err != nil {
		unix.Close(fd)
		return -1, err
	}
	if after.Mode&unix.S_IFMT != unix.S_IFREG || before.Dev != after.Dev || before.Ino != after.Ino {
		unix.Close(fd)
		return -1, fmt.Errorf("input changed during opening or is not a regular file")
	}
	return fd, nil
}
