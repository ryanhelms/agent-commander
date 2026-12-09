//go:build darwin || linux

// Package privatestore provides private directory primitives. OpenDirectory
// alone does not check repository placement or isolate same-user processes.
// OpenSecurityStore adds repository checks for owner-local security state;
// worker isolation requires a separate operating-system boundary.
package privatestore

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// Directory retains every directory handle in the original absolute path.
// Its methods reject detected path changes. Another process with the same UID
// can still move a directory between checks or access its contents directly.
type Directory struct {
	mu                 sync.Mutex
	parts              []string
	dirs               []*os.File
	guard              func(*Directory) error
	lock               *os.File
	extra              []*os.File
	reserved           []string
	legacyReadableLeaf bool
}

// ErrWriteUncertain indicates replacement occurred but durability or final
// path validation could not be confirmed. Reopen and inspect before retrying.
var ErrWriteUncertain = errors.New("private store write may have committed")

// OpenDirectory opens an existing private directory without following symlinks.
// It does not create directories and does not establish repository exclusion.
func OpenDirectory(path string) (*Directory, error) {
	return openDirectory(path, false)
}

// LegacyDirectory is a read-only handle used to migrate existing private
// files from an owner-controlled directory that may be searchable by others.
// It does not establish a safe destination for new security state.
type LegacyDirectory struct{ dir *Directory }

// OpenLegacyDirectory opens an existing owner-controlled directory without
// following symlinks. Its leaf may be readable/searchable by others, but may
// not be writable by them or have special mode bits. Read files must still be
// private, regular, owner-owned, singly linked and ACL-checked.
func OpenLegacyDirectory(path string) (*LegacyDirectory, error) {
	dir, err := openDirectory(path, true)
	if err != nil {
		return nil, err
	}
	return &LegacyDirectory{dir: dir}, nil
}

func (d *LegacyDirectory) ReadEntry(name string, maxBytes int64) ([]byte, bool, error) {
	if d == nil || d.dir == nil {
		return nil, false, errors.New("legacy directory is closed")
	}
	return d.dir.ReadEntry(name, maxBytes)
}

func (d *LegacyDirectory) Close() error {
	if d == nil || d.dir == nil {
		return errors.New("legacy directory is closed")
	}
	return d.dir.Close()
}

func openDirectory(path string, legacyReadableLeaf bool) (*Directory, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("directory path must be absolute and clean")
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if path == "/" {
		parts = nil
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	d := &Directory{parts: parts, dirs: []*os.File{os.NewFile(uintptr(fd), "/")}, legacyReadableLeaf: legacyReadableLeaf}
	owned := true
	defer closeDirectoryOnPanic(func() error {
		if !owned {
			return nil
		}
		owned = false
		return d.Close()
	})
	for _, part := range parts {
		fd, err = unix.Openat(int(d.dirs[len(d.dirs)-1].Fd()), part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			owned = false
			d.Close()
			return nil, err
		}
		d.dirs = append(d.dirs, os.NewFile(uintptr(fd), part))
	}
	if err := d.validate(); err != nil {
		owned = false
		d.Close()
		return nil, err
	}
	return d, nil
}

// Attempt to close the held chain on a recoverable panic, while preserving
// that original panic even if closing fails or panics. A failed close remains
// uncertain; fatal runtime failures and descriptors not yet held are outside
// this best-effort guard.
func closeDirectoryOnPanic(closeHeld func() error) {
	if recovered := recover(); recovered != nil {
		func() {
			defer func() { _ = recover() }()
			_ = closeHeld()
		}()
		panic(recovered)
	}
}

func (d *Directory) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	var result error
	if d.lock != nil {
		result = errors.Join(result, d.lock.Close())
		d.lock = nil
	}
	for _, f := range d.extra {
		result = errors.Join(result, f.Close())
	}
	d.extra = nil
	for _, dir := range d.dirs {
		result = errors.Join(result, dir.Close())
	}
	d.dirs = nil
	return result
}

func (d *Directory) validate() error {
	if len(d.dirs) != len(d.parts)+1 {
		return errors.New("private directory is closed")
	}
	for i, dir := range d.dirs {
		leaf := i == len(d.dirs)-1
		if leaf && d.legacyReadableLeaf {
			if err := validateLegacyDirectory(dir); err != nil {
				return err
			}
		} else if err := validateDirectory(dir, leaf); err != nil {
			return err
		}
		if i == 0 {
			continue
		}
		var opened, current unix.Stat_t
		if err := unix.Fstat(int(dir.Fd()), &opened); err != nil {
			return err
		}
		if err := unix.Fstatat(int(d.dirs[i-1].Fd()), d.parts[i-1], &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		if opened.Dev != current.Dev || opened.Ino != current.Ino || current.Mode&unix.S_IFMT != unix.S_IFDIR {
			return errors.New("private directory path changed")
		}
	}
	if d.lock != nil {
		if err := validateFile(d.lock); err != nil {
			return err
		}
		if err := matchEntry(int(d.dirs[len(d.dirs)-1].Fd()), ".lock", d.lock); err != nil {
			return err
		}
	}
	if d.guard != nil {
		return d.guard(d)
	}
	return nil
}

func validateLegacyDirectory(dir *os.File) error {
	if err := validateDirectory(dir, false); err != nil {
		return err
	}
	var st unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &st); err != nil {
		return err
	}
	if st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 || st.Mode&07000 != 0 {
		return errors.New("legacy directory must be owner-controlled and not writable by others")
	}
	return nil
}

func validateDirectory(dir *os.File, leaf bool) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || (st.Uid != 0 && st.Uid != uint32(os.Geteuid())) {
		return errors.New("private directory has an untrusted owner or type")
	}
	if leaf {
		if st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 || st.Mode&07000 != 0 {
			return errors.New("private directory must be owned by the current user and private")
		}
	} else if st.Mode&0022 != 0 && st.Mode&unix.S_ISVTX == 0 {
		return errors.New("private directory ancestor is writable by others")
	}
	return checkACL(dir)
}

func validateFile(file *os.File) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 || st.Mode&07000 != 0 || st.Nlink != 1 {
		return errors.New("private file must be regular, private, owned and have one link")
	}
	return checkACL(file)
}

func validName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00")
}

// Read opens a regular private file relative to the held directory.
func (d *Directory) Read(name string, maxBytes int64) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	data, exists, err := d.readLocked(name, maxBytes)
	if err == nil && !exists {
		return nil, os.ErrNotExist
	}
	return data, err
}

// ReadEntry distinguishes a missing file from an unavailable directory or
// checkout inventory, even when those failures also wrap os.ErrNotExist.
func (d *Directory) ReadEntry(name string, maxBytes int64) ([]byte, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.readLocked(name, maxBytes)
}

// confirmEntry syncs the validated current file and its containing directory.
func (d *Directory) confirmEntry(name string, maxBytes int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.confirmEntryLocked(name, maxBytes)
}

func (d *Directory) confirmEntryLocked(name string, maxBytes int64) error {
	_, exists, err := d.readLocked(name, maxBytes)
	if err != nil {
		return err
	}
	if !exists {
		return os.ErrNotExist
	}
	fd, err := unix.Openat(int(d.dirs[len(d.dirs)-1].Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	if err := validateFile(file); err != nil {
		return err
	}
	if err := matchEntry(int(d.dirs[len(d.dirs)-1].Fd()), name, file); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := d.dirs[len(d.dirs)-1].Sync(); err != nil {
		return err
	}
	if err := d.validate(); err != nil {
		return err
	}
	return matchEntry(int(d.dirs[len(d.dirs)-1].Fd()), name, file)
}

// readLocked distinguishes a missing entry from a missing or invalid parent.
// The caller must hold d.mu.
func (d *Directory) readLocked(name string, maxBytes int64) ([]byte, bool, error) {
	if !validName(name) || d.lock != nil && strings.EqualFold(name, ".lock") || maxBytes < 0 || maxBytes == math.MaxInt64 {
		return nil, false, errors.New("invalid file name or size limit")
	}
	if err := d.validate(); err != nil {
		return nil, false, err
	}
	fd, err := unix.Openat(int(d.dirs[len(d.dirs)-1].Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			if err := d.validate(); err != nil {
				return nil, false, err
			}
			return nil, false, nil
		}
		return nil, false, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	if err := validateFile(file); err != nil {
		return nil, false, err
	}
	if err := matchEntry(int(d.dirs[len(d.dirs)-1].Fd()), name, file); err != nil {
		return nil, false, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > maxBytes {
		return nil, false, errors.New("private file exceeds size limit")
	}
	if err := d.validate(); err != nil {
		return nil, false, err
	}
	if err := validateFile(file); err != nil {
		return nil, false, err
	}
	if err := matchEntry(int(d.dirs[len(d.dirs)-1].Fd()), name, file); err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func matchEntry(dir int, name string, file *os.File) error {
	var opened, current unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &opened); err != nil {
		return err
	}
	if err := unix.Fstatat(dir, name, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if opened.Dev != current.Dev || opened.Ino != current.Ino || current.Mode&unix.S_IFMT != unix.S_IFREG {
		return errors.New("private file path changed")
	}
	return nil
}

// WriteAtomic writes a private temporary file and atomically replaces name.
// A post-rename error can mean the write took effect without confirmed durability.
func (d *Directory) WriteAtomic(name string, data []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.writeAtomicLocked(name, data)
}

// UpdateAtomic serializes a bounded read-modify-write through this Directory.
// A missing record is passed as (nil, false); a callback error leaves it
// unchanged. Both current and replacement contents must fit maxBytes. A
// post-rename failure returns ErrWriteUncertain; inspect state before retrying.
// The callback runs with the directory mutex held; it must be free of side
// effects, must not call methods on this Directory and must respect the lock
// order used by other callers. Serialization across processes requires all
// writers to use the same exclusively held security store.
func (d *Directory) UpdateAtomic(name string, maxBytes int64, update func([]byte, bool) ([]byte, error)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if update == nil {
		return errors.New("private store update callback is required")
	}
	current, exists, err := d.readLocked(name, maxBytes)
	if err != nil {
		return err
	}
	next, err := update(current, exists)
	if err != nil {
		return err
	}
	if int64(len(next)) > maxBytes {
		return errors.New("private file exceeds size limit")
	}
	return d.writeAtomicLocked(name, next)
}

// The caller must hold d.mu.
func (d *Directory) writeAtomicLocked(name string, data []byte) error {
	if !validName(name) || d.lock != nil && strings.EqualFold(name, ".lock") {
		return errors.New("invalid file name")
	}
	for _, reserved := range d.reserved {
		if strings.EqualFold(name, reserved) {
			return errors.New("reserved private file name")
		}
	}
	if err := d.validate(); err != nil {
		return err
	}
	dir := int(d.dirs[len(d.dirs)-1].Fd())
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	temp := ".tmp-" + hex.EncodeToString(random[:])
	fd, err := unix.Openat(dir, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), temp)
	defer file.Close()
	defer unix.Unlinkat(dir, temp, 0)
	if err := validateFile(file); err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := validateFile(file); err != nil {
		return err
	}
	if err := d.validate(); err != nil {
		return err
	}
	if err := matchEntry(dir, temp, file); err != nil {
		return err
	}
	fd, err = unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err == nil {
		existing := os.NewFile(uintptr(fd), name)
		err = validateFile(existing)
		if err == nil {
			err = matchEntry(dir, name, existing)
		}
		existing.Close()
		if err != nil {
			return err
		}
	} else if !errors.Is(err, unix.ENOENT) {
		return err
	}
	if err := unix.Renameat(dir, temp, dir, name); err != nil {
		return err
	}
	if err := d.validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrWriteUncertain, err)
	}
	if err := d.dirs[len(d.dirs)-1].Sync(); err != nil {
		return fmt.Errorf("%w: %v", ErrWriteUncertain, err)
	}
	return nil
}
