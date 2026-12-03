//go:build darwin

package privatestore

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

// This provisional fixed location is a prerequisite for a future installer;
// the broker cannot select it from a request, environment or checkout.
const brokerAnchorPath = "/Library/Application Support/Agent Commander/BrokerSecurity"

// BrokerAnchor retains an existing root-owned directory chain. It is not a
// store and provides no access to records. It does not establish repository
// placement, signed caller identity, worker isolation, enrollment or authority.
// A future store constructor must independently prove checkout and Git
// exclusion against this same held anchor before any security-state creation.
// Each held component must report a supported mount whose mounter UID is root;
// non-root or ambiguous metadata is unavailable even if otherwise usable.
// This observation cannot establish source ownership or exclude physical aliases.
// The trusted root installer/administrator can still change the filesystem
// between checks; this type detects only changes its checks observe.
type BrokerAnchor struct {
	mu       sync.Mutex
	dir      *Directory
	identity instanceIdentity
	mounts   []brokerMountEvidence
}

// OpenBrokerAnchor opens only the fixed, already existing root-owned directory.
// It creates no files or directories and returns no raw descriptor. This is a
// preliminary OS protection check, not authorization to write security state.
func OpenBrokerAnchor() (*BrokerAnchor, error) {
	if os.Geteuid() != 0 {
		return nil, ErrBrokerAnchorUnavailable
	}
	dir, err := OpenDirectory(brokerAnchorPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBrokerAnchorUnavailable, err)
	}
	anchor := &BrokerAnchor{dir: dir}
	owned := true
	// Once acquired, keep the chain owned even if a later check panics. The
	// bridge treats the panic as unavailable; cleanup is best effort only.
	defer func() {
		if recovered := recover(); recovered != nil {
			if owned {
				owned = false
				func() {
					defer func() { _ = recover() }()
					_ = anchor.Close()
				}()
			}
			panic(recovered)
		}
	}()
	anchor.identity, anchor.mounts, err = captureBrokerAnchor(dir)
	if err == nil {
		err = anchor.Validate()
	}
	if err != nil {
		owned = false // One close attempt; its outcome may be uncertain.
		return nil, errors.Join(fmt.Errorf("%w: %v", ErrBrokerAnchorUnavailable, err), anchor.Close())
	}
	owned = false // Ownership passes to the caller.
	return anchor, nil
}

func captureBrokerAnchor(dir *Directory) (instanceIdentity, []brokerMountEvidence, error) {
	dir.mu.Lock()
	defer dir.mu.Unlock()
	identity, err := directoryIdentity(dir.dirs[len(dir.dirs)-1])
	if err != nil {
		return instanceIdentity{}, nil, err
	}
	mounts := make([]brokerMountEvidence, 0, len(dir.dirs))
	for _, part := range dir.dirs {
		mount, err := readBrokerMount(part)
		if err != nil {
			return instanceIdentity{}, nil, err
		}
		mounts = append(mounts, mount)
	}
	return identity, mounts, nil
}

// Validate rechecks the held chain, including detected path/mount replacement.
// It is a point-in-time check and cannot establish checkout exclusion.
func (a *BrokerAnchor) Validate() error {
	if a == nil {
		return ErrBrokerAnchorUnavailable
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dir == nil || os.Geteuid() != 0 {
		return ErrBrokerAnchorUnavailable
	}
	d := a.dir
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrBrokerAnchorUnavailable, err)
	}
	if len(a.mounts) != len(d.dirs) {
		return ErrBrokerAnchorUnavailable
	}
	observed := make([]brokerMountEvidence, 0, len(d.dirs))
	for i, held := range d.dirs {
		var st unix.Stat_t
		if err := unix.Fstat(int(held.Fd()), &st); err != nil || !brokerAnchorMode(st.Uid, uint32(st.Mode), i == len(d.dirs)-1) {
			return ErrBrokerAnchorUnavailable
		}
		mount, err := readBrokerMount(held)
		if err != nil {
			return ErrBrokerAnchorUnavailable
		}
		observed = append(observed, mount)
		var fd int
		if i == 0 {
			fd, err = unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		} else {
			fd, err = unix.Openat(int(d.dirs[i-1].Fd()), d.parts[i-1], unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		}
		if err != nil {
			return ErrBrokerAnchorUnavailable
		}
		current := os.NewFile(uintptr(fd), "broker-anchor")
		err = compareBrokerMount(held, current)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrBrokerAnchorUnavailable, err)
		}
	}
	if !brokerMountChainMatches(a.mounts, observed) {
		return ErrBrokerAnchorUnavailable
	}
	identity, err := directoryIdentity(d.dirs[len(d.dirs)-1])
	if err != nil || identity != a.identity {
		return ErrBrokerAnchorUnavailable
	}
	return nil
}

func compareBrokerMount(held, current *os.File) (err error) {
	defer func() { err = errors.Join(err, current.Close()) }()
	return sameOpenedMount(held, current)
}

func brokerAnchorMode(uid, mode uint32, leaf bool) bool {
	if uid != 0 || mode&unix.S_IFMT != unix.S_IFDIR || mode&07000 != 0 {
		return false
	}
	if leaf {
		return mode&0077 == 0
	}
	return mode&0022 == 0
}

func (a *BrokerAnchor) Close() error {
	if a == nil {
		return ErrBrokerAnchorUnavailable
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dir == nil {
		return ErrBrokerAnchorUnavailable
	}
	err := a.dir.Close()
	a.dir = nil
	return err
}
