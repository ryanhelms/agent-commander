//go:build darwin || linux

package privatestore

import (
	"errors"
	"os"
)

// ErrLegacyOverlap indicates that a legacy source and its protected
// destination are the same directory or one contains the other.
var ErrLegacyOverlap = errors.New("legacy source overlaps protected store")

// CheckLegacyDirectory compares the held source directory with the enrolled
// service state directory, checking both path guards and physical overlap
// under the same lock. A source that contains the store (including HOME or
// ~/.agent-commander) or is inside it is refused. Detected mount transitions
// below the common ancestor are unavailable even when disjoint; some mount
// aliases may not be detected. This does not fence later same-user directory
// or mount mutations or prove that an unknown checkout cannot be created.
func (s *InstanceStore) CheckLegacyDirectory(source *LegacyDirectory) error {
	return s.checkLegacyDirectory(source, nil)
}

// CheckLegacyDirectoryForRecovery performs the same held-descriptor check
// only for the exact authenticated pending transaction. It does not authorize
// recovery; recovery checks the intent and replacement again independently.
func (s *InstanceStore) CheckLegacyDirectoryForRecovery(source *LegacyDirectory, expected PendingTransaction) error {
	return s.checkLegacyDirectory(source, &expected)
}

// Lock order is InstanceStore, protected Directory, then LegacyDirectory.
// Callers must not hold a source lock when entering a store operation.
func (s *InstanceStore) checkLegacyDirectory(source *LegacyDirectory, expected *PendingTransaction) error {
	if s == nil || source == nil || source.dir == nil {
		return errors.New("instance store or legacy directory is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir == nil {
		return errors.New("instance store is closed")
	}
	s.dir.mu.Lock()
	defer s.dir.mu.Unlock()
	if expected == nil {
		if err := s.requireNoTransactionLocked(); err != nil {
			return err
		}
	} else if err := s.verifyPendingIdentityLocked(*expected); err != nil {
		return err
	}
	source.dir.mu.Lock()
	defer source.dir.mu.Unlock()
	if len(s.dir.extra) != 1 || len(source.dir.dirs) == 0 {
		return ErrInstanceIdentityUnavailable
	}
	if err := s.dir.validate(); err != nil {
		return err
	}
	if err := source.dir.validate(); err != nil {
		return err
	}
	enrolled, err := s.dir.extra[0].Stat()
	if err != nil {
		return err
	}
	opened, err := source.dir.dirs[len(source.dir.dirs)-1].Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(enrolled, opened) {
		return ErrInstanceReplaced
	}
	if err := rejectLegacyOverlap(s.dir, source.dir); err != nil {
		return err
	}
	if err := source.dir.validate(); err != nil {
		return err
	}
	return s.dir.validate()
}

// Caller holds both directory mutexes. Compare held identities rather than
// path spellings so case and mount aliases cannot hide detected ancestry.
func rejectLegacyOverlap(protected, source *Directory) error {
	if len(protected.dirs) == 0 || len(source.dirs) == 0 {
		return ErrInstanceIdentityUnavailable
	}
	sourceLeaf, err := source.dirs[len(source.dirs)-1].Stat()
	if err != nil {
		return err
	}
	protectedLeaf, err := protected.dirs[len(protected.dirs)-1].Stat()
	if err != nil {
		return err
	}
	for _, ancestor := range protected.dirs {
		info, err := ancestor.Stat()
		if err != nil {
			return err
		}
		if os.SameFile(sourceLeaf, info) {
			return ErrLegacyOverlap
		}
	}
	for _, ancestor := range source.dirs {
		info, err := ancestor.Stat()
		if err != nil {
			return err
		}
		if os.SameFile(protectedLeaf, info) {
			return ErrLegacyOverlap
		}
	}
	return comparableMountTopology(protected.dirs, source.dirs)
}
