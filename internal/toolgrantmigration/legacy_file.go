package toolgrantmigration

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"agentcommander.network/hostkit/privatestore"
)

const legacyGrantFile = "tool-grants.json"

var (
	ErrLegacyMissing = errors.New("legacy tool grant file is missing")
	ErrLegacyChanged = errors.New("legacy tool grant file changed during staging")
)

func closeLegacySource(result *error, source io.Closer) {
	closeErr := source.Close()
	if *result == nil {
		*result = closeErr
	} else if closeErr != nil {
		*result = errors.Join(*result, closeErr)
	}
}

// StageLegacyFile reads the existing grant file through a held, private
// directory handle, stages its exact bytes, and checks the source again. It
// does not change or remove the legacy file, stop legacy writers, or make the
// protected copy authoritative. A successful return only describes the two
// observations made by this call: the caller must fence every old writer and
// revalidate before an eventual cutover. If the source changes during staging,
// the protected copy remains available for explicit reconciliation. A close
// failure can also follow a completed stage; an error does not imply rollback.
//
// The selected stateDir must be an absolute, canonical path to the legacy
// directory. Directory and file ownership, ACL, no-follow, and replacement
// checks are supplied by privatestore; unsupported filesystems fail closed.
func StageLegacyFile(target *privatestore.InstanceStore, stateDir string) (resultErr error) {
	if target == nil {
		return errors.New("instance store is required")
	}
	if err := target.CheckStateDirectory(stateDir); err != nil {
		return fmt.Errorf("verify legacy service state directory: %w", err)
	}
	source, err := privatestore.OpenLegacyDirectory(stateDir)
	if err != nil {
		return fmt.Errorf("open legacy grant directory: %w", err)
	}
	defer closeLegacySource(&resultErr, source)
	if err := target.CheckLegacyDirectory(source); err != nil {
		return err
	}
	if err := stageLegacyFile(target, source); err != nil {
		return err
	}
	return target.CheckLegacyDirectory(source)
}

type legacySource interface {
	ReadEntry(name string, maxBytes int64) ([]byte, bool, error)
}

func stageLegacyFile(target store, source legacySource) error {
	before, exists, err := source.ReadEntry(legacyGrantFile, maxBytes)
	if err != nil {
		return fmt.Errorf("read legacy grants: %w", err)
	}
	if !exists {
		return ErrLegacyMissing
	}
	if err := stage(target, before); err != nil {
		return err
	}
	after, exists, err := source.ReadEntry(legacyGrantFile, maxBytes)
	if err != nil {
		return fmt.Errorf("recheck legacy grants: %w", err)
	}
	if !exists || !bytes.Equal(before, after) {
		return ErrLegacyChanged
	}
	return nil
}

// InspectLegacyFile repeats the descriptor-backed read before comparing it
// with an existing protected copy. It does not fence subsequent legacy writes.
func InspectLegacyFile(target *privatestore.InstanceStore, stateDir string) (resultErr error) {
	if target == nil {
		return errors.New("instance store is required")
	}
	if err := target.CheckStateDirectory(stateDir); err != nil {
		return fmt.Errorf("verify legacy service state directory: %w", err)
	}
	source, err := privatestore.OpenLegacyDirectory(stateDir)
	if err != nil {
		return fmt.Errorf("open legacy grant directory: %w", err)
	}
	defer closeLegacySource(&resultErr, source)
	if err := target.CheckLegacyDirectory(source); err != nil {
		return err
	}
	raw, exists, err := source.ReadEntry(legacyGrantFile, maxBytes)
	if err != nil {
		return fmt.Errorf("read legacy grants: %w", err)
	}
	if !exists {
		return ErrLegacyMissing
	}
	if err := inspect(target, raw); err != nil {
		return err
	}
	return target.CheckLegacyDirectory(source)
}
