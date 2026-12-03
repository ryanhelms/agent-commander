//go:build darwin || linux

package privatestore

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

// LegacyServiceLock holds the existing service.lock and its directory path.
// Validate detects observed path, mount, file-protection and lock replacement;
// it cannot prevent a change immediately after a check. Flock is advisory and
// only coordinates processes that lock the same inode. This is not a fence
// against direct writers, old processes locking a replacement inode, same-UID
// workers, or unsupported mount aliases, and is not a migration authorization.
// The caller owns this lease and must drain all writers before closing it.
type LegacyServiceLock struct {
	mu   sync.Mutex
	dir  *LegacyDirectory
	file *os.File
}

// OpenLegacyServiceLock opens an existing lock relative to a held, verified
// legacy state directory. It never creates or modifies the file or directory.
// All path components must be clean and non-symlinked; owner/mode/ACL and
// platform filesystem checks are those of OpenLegacyDirectory. A busy legacy
// flock returns ErrStoreBusy. Callers must not equate possession of this lease
// with repository exclusion, migration completion, or process isolation.
func OpenLegacyServiceLock(stateDir string) (*LegacyServiceLock, error) {
	dir, err := OpenLegacyDirectory(stateDir)
	if err != nil {
		return nil, err
	}
	cleanup := func(err error) (*LegacyServiceLock, error) { return nil, errors.Join(err, dir.Close()) }
	d := dir.dir
	d.mu.Lock()
	fd, err := unix.Openat(int(d.dirs[len(d.dirs)-1].Fd()), "service.lock", unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		d.mu.Unlock()
		return cleanup(err)
	}
	file := os.NewFile(uintptr(fd), "service.lock")
	if err = validateFile(file); err == nil {
		err = matchEntry(int(d.dirs[len(d.dirs)-1].Fd()), "service.lock", file)
	}
	if err == nil {
		err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
	}
	d.mu.Unlock()
	if err != nil {
		_ = file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			err = ErrStoreBusy
		}
		return cleanup(err)
	}
	lease := &LegacyServiceLock{dir: dir, file: file}
	if err := lease.Validate(); err != nil {
		return nil, errors.Join(err, lease.Close())
	}
	return lease, nil
}

// Validate checks that the held lock is still the service.lock reached through
// the originally opened, safe directory chain and the same detected mounts.
// It cannot prove the check remains true after returning. Never call it while
// holding a LegacyDirectory mutex or a callback that re-enters this lease.
func (l *LegacyServiceLock) Validate() error {
	if l == nil {
		return errors.New("legacy service lock is closed")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.dir == nil || l.dir.dir == nil || l.file == nil {
		return errors.New("legacy service lock is closed")
	}
	d := l.dir.dir
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validate(); err != nil {
		return err
	}
	if err := validateFile(l.file); err != nil {
		return err
	}
	if err := matchEntry(int(d.dirs[len(d.dirs)-1].Fd()), "service.lock", l.file); err != nil {
		return err
	}
	directoryMount, err := mountIdentity(d.dirs[len(d.dirs)-1])
	if err != nil {
		return err
	}
	lockMount, err := mountIdentity(l.file)
	if err != nil {
		return err
	}
	if directoryMount != lockMount {
		return fmt.Errorf("%w: legacy service lock is a separate mount", ErrInstanceIdentityUnavailable)
	}
	// Compare freshly reopened path entries to held descriptors, including
	// mount identity. This catches a bind mount over the same inode on Linux.
	for i, held := range d.dirs {
		var fd int
		var err error
		if i == 0 {
			fd, err = unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		} else {
			fd, err = unix.Openat(int(d.dirs[i-1].Fd()), d.parts[i-1], unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		}
		if err != nil {
			return err
		}
		current := os.NewFile(uintptr(fd), "directory")
		err = sameOpenedMount(held, current)
		closeErr := current.Close()
		if err != nil || closeErr != nil {
			return errors.Join(err, closeErr)
		}
	}
	fd, err := unix.Openat(int(d.dirs[len(d.dirs)-1].Fd()), "service.lock", unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	current := os.NewFile(uintptr(fd), "service.lock")
	err = sameOpenedMount(l.file, current)
	closeErr := current.Close()
	return errors.Join(err, closeErr)
}

func sameOpenedMount(held, current *os.File) error {
	oldInfo, err := held.Stat()
	if err != nil {
		return err
	}
	newInfo, err := current.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(oldInfo, newInfo) {
		return errors.New("legacy service lock path changed")
	}
	oldMount, err := mountIdentity(held)
	if err != nil {
		return err
	}
	newMount, err := mountIdentity(current)
	if err != nil {
		return err
	}
	if oldMount != newMount {
		return fmt.Errorf("%w: legacy service lock mount changed", ErrInstanceIdentityUnavailable)
	}
	return nil
}

// Close releases the flock and all held directory descriptors. It does not
// wait for service handlers or background writers; the owner must drain them.
func (l *LegacyServiceLock) Close() error {
	if l == nil {
		return errors.New("legacy service lock is closed")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil || l.dir == nil {
		return errors.New("legacy service lock is closed")
	}
	err := errors.Join(l.file.Close(), l.dir.Close())
	l.file, l.dir = nil, nil
	return err
}
