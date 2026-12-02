//go:build darwin || linux

package privatestore

import (
	"errors"
	"os"
)

// CheckLegacyDirectory compares the held source directory with the enrolled
// service state directory, checking both path guards under the same lock. It
// does not fence mutations of source files or same-user ABA changes.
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
	if err := source.dir.validate(); err != nil {
		return err
	}
	return s.dir.validate()
}
