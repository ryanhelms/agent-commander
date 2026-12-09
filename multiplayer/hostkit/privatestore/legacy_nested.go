//go:build darwin || linux

package privatestore

import (
	"errors"
	"io"
	"os"
	"sort"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const (
	legacyNestedMaxDepth   = 2
	legacyNestedMaxEntries = 16384
	legacyNestedMaxBytes   = 16 << 20
)

var ErrLegacyBounds = errors.New("legacy nested read exceeds limits")
var ErrLegacyChanged = errors.New("legacy nested source changed")

// ListNested returns a bounded, sorted list of untrusted entry names in a
// descendant directory. exists=false means a component is genuinely absent;
// symlinks and unsafe directories are errors. Names are not file validation.
// This is an independent read, not a snapshot or an authorization decision.
func (d *LegacyDirectory) ListNested(components []string, maxEntries int) ([]string, bool, error) {
	if d == nil || d.dir == nil {
		return nil, false, errors.New("legacy directory is closed")
	}
	if maxEntries < 0 || maxEntries > legacyNestedMaxEntries {
		return nil, false, ErrLegacyBounds
	}
	d.dir.mu.Lock()
	defer d.dir.mu.Unlock()
	nested, exists, err := openLegacyNestedLocked(d.dir, components)
	if err != nil || !exists {
		return nil, exists, err
	}
	defer nested.close()
	fd, err := unix.Openat(nested.leaf(), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false, err
	}
	f := os.NewFile(uintptr(fd), ".")
	names, err := f.Readdirnames(maxEntries + 1)
	closeErr := f.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, err
	}
	if closeErr != nil {
		return nil, false, closeErr
	}
	if len(names) > maxEntries {
		return nil, false, ErrLegacyBounds
	}
	for _, name := range names {
		if !validLegacyNestedName(name) {
			return nil, false, errors.New("invalid legacy entry name")
		}
	}
	if err := nested.validate(); err != nil {
		return nil, false, err
	}
	sort.Strings(names)
	return names, true, nil
}

// ReadNestedEntry reads one private regular file through held descendant
// descriptors. Absence is distinct from a missing or invalid root, symlink,
// special file, changed ancestor, unavailable mount identity, or unsafe ACL.
// Concurrent writers are not fenced; callers must not treat independent reads
// as a consistent snapshot or as permission to cut over live authority.
func (d *LegacyDirectory) ReadNestedEntry(components []string, name string, maxBytes int64) ([]byte, bool, error) {
	if d == nil || d.dir == nil {
		return nil, false, errors.New("legacy directory is closed")
	}
	if !validLegacyNestedName(name) || maxBytes < 0 || maxBytes > legacyNestedMaxBytes {
		return nil, false, ErrLegacyBounds
	}
	d.dir.mu.Lock()
	defer d.dir.mu.Unlock()
	nested, exists, err := openLegacyNestedLocked(d.dir, components)
	if err != nil || !exists {
		return nil, exists, err
	}
	defer nested.close()
	var entry unix.Stat_t
	if err := unix.Fstatat(nested.leaf(), name, &entry, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nested.missing(name)
		}
		return nil, false, err
	}
	if entry.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, false, errors.New("legacy entry is not a regular file")
	}
	fd, err := unix.Openat(nested.leaf(), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	if err := validateFile(file); err != nil {
		return nil, false, err
	}
	if err := matchEntry(nested.leaf(), name, file); err != nil {
		return nil, false, err
	}
	var opened unix.Stat_t
	if err := unix.Fstat(fd, &opened); err != nil {
		return nil, false, err
	}
	if opened.Dev != entry.Dev || opened.Ino != entry.Ino {
		return nil, false, ErrLegacyChanged
	}
	mount, err := mountIdentity(file)
	if err != nil {
		return nil, false, err
	}
	if mount != nested.mount {
		return nil, false, ErrInstanceIdentityUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > maxBytes {
		return nil, false, ErrLegacyBounds
	}
	if err := nested.validate(); err != nil {
		return nil, false, err
	}
	if err := validateFile(file); err != nil {
		return nil, false, err
	}
	if err := matchEntry(nested.leaf(), name, file); err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func validLegacyNestedName(name string) bool {
	return validName(name) && len(name) <= 255 && utf8.ValidString(name)
}

// legacyNested is used only while root.mu is held. It owns child descriptors,
// never the root, and has no lifetime beyond one enumeration or read.
type legacyNested struct {
	root  *Directory
	dirs  []*os.File
	names []string
	mount string
}

func (n *legacyNested) leaf() int {
	if len(n.dirs) == 0 {
		return int(n.root.dirs[len(n.root.dirs)-1].Fd())
	}
	return int(n.dirs[len(n.dirs)-1].Fd())
}

func (n *legacyNested) close() {
	for i := len(n.dirs) - 1; i >= 0; i-- {
		_ = n.dirs[i].Close()
	}
}

func openLegacyNestedLocked(root *Directory, components []string) (*legacyNested, bool, error) {
	if len(components) > legacyNestedMaxDepth {
		return nil, false, ErrLegacyBounds
	}
	for _, component := range components {
		if !validLegacyNestedName(component) {
			return nil, false, ErrLegacyBounds
		}
	}
	if err := root.validate(); err != nil {
		return nil, false, err
	}
	n := &legacyNested{root: root}
	var err error
	n.mount, err = mountIdentity(root.dirs[len(root.dirs)-1])
	if err != nil {
		return nil, false, err
	}
	for _, component := range components {
		parent := n.leaf()
		var before unix.Stat_t
		if err := unix.Fstatat(parent, component, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			if errors.Is(err, unix.ENOENT) {
				_, exists, checkErr := n.missing(component)
				n.close()
				return nil, exists, checkErr
			}
			n.close()
			return nil, false, err
		}
		if before.Mode&unix.S_IFMT != unix.S_IFDIR {
			n.close()
			return nil, false, errors.New("legacy component is not a directory")
		}
		fd, err := unix.Openat(parent, component, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			n.close()
			return nil, false, err
		}
		child := os.NewFile(uintptr(fd), component)
		n.dirs = append(n.dirs, child)
		n.names = append(n.names, component)
		var opened unix.Stat_t
		if err := unix.Fstat(fd, &opened); err != nil {
			n.close()
			return nil, false, err
		}
		if opened.Dev != before.Dev || opened.Ino != before.Ino {
			n.close()
			return nil, false, ErrLegacyChanged
		}
		if err := n.validate(); err != nil {
			n.close()
			return nil, false, err
		}
	}
	return n, true, nil
}

func (n *legacyNested) validate() error {
	if err := n.root.validate(); err != nil {
		return err
	}
	parent := int(n.root.dirs[len(n.root.dirs)-1].Fd())
	for i, child := range n.dirs {
		if err := validateLegacyDirectory(child); err != nil {
			return err
		}
		var opened, current unix.Stat_t
		if err := unix.Fstat(int(child.Fd()), &opened); err != nil {
			return err
		}
		if err := unix.Fstatat(parent, n.names[i], &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return ErrLegacyChanged
		}
		if current.Mode&unix.S_IFMT != unix.S_IFDIR || opened.Dev != current.Dev || opened.Ino != current.Ino {
			return ErrLegacyChanged
		}
		mount, err := mountIdentity(child)
		if err != nil {
			return err
		}
		if mount != n.mount {
			return ErrInstanceIdentityUnavailable
		}
		parent = int(child.Fd())
	}
	return nil
}

func (n *legacyNested) missing(name string) ([]byte, bool, error) {
	if err := n.validate(); err != nil {
		return nil, false, err
	}
	var current unix.Stat_t
	err := unix.Fstatat(n.leaf(), name, &current, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return nil, false, ErrLegacyChanged
}
