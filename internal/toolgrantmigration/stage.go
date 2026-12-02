// Package toolgrantmigration prepares legacy tool grants for a later, explicit
// service cutover. It does not make the protected copy authoritative.
package toolgrantmigration

import (
	"bytes"
	"errors"
	"fmt"

	"agentcommander.network/hostkit/privatestore"
	"agentcommander/internal/toolregistry"
)

const recordName = "tool-grants-migration-v1.json"
const maxBytes = 64 << 10

var (
	ErrAlreadyStaged  = errors.New("tool grant migration is already staged")
	ErrStagedMissing  = errors.New("tool grant migration is not staged")
	ErrStagedMismatch = errors.New("tool grant migration differs from the supplied legacy snapshot")
)

type store interface {
	ReadEntry(string, int64) ([]byte, bool, error)
	UpdateAtomic(string, int64, func([]byte, bool) ([]byte, error)) error
}

// Stage makes a single protected copy of the exact legacy bytes in an already
// initialized instance store. It validates the existing structural grant
// semantics without binding tools; it does not establish authorization,
// validate plugin settings against the installed tool generation, reject all
// ambiguous JSON accepted by the legacy parser, or stop older writers.
//
// The caller must select and safely read the legacy file. This method neither
// modifies that file nor changes any live grant reader. If a write has an
// uncertain outcome, explicit InstanceStore recovery is required before
// Inspect or another operation; never fall back to the legacy file as a
// consequence of that error. Before cutover the service must stop or fence old
// writers, re-read and compare the legacy bytes, apply strict canonical JSON
// validation, validate current tool generations and settings, and make the
// protected store the sole authority atomically.
func Stage(target *privatestore.InstanceStore, legacy []byte) error {
	if target == nil {
		return errors.New("instance store is required")
	}
	return stage(target, legacy)
}

func stage(target store, legacy []byte) error {
	if _, err := toolregistry.LoadSnapshot(legacy); err != nil {
		return fmt.Errorf("validate legacy tool grants: %w", err)
	}
	// Freeze the caller's snapshot before the store's journal computes its
	// replacement MAC. The caller must not mutate legacy during the call.
	replacement := bytes.Clone(legacy)
	return target.UpdateAtomic(recordName, maxBytes, func(_ []byte, exists bool) ([]byte, error) {
		if exists {
			return nil, ErrAlreadyStaged
		}
		return replacement, nil
	})
}

// Inspect compares a staged copy with the caller's freshly read legacy bytes.
// It propagates store recovery errors and never interprets one as absence or
// permission to use an older file. A match is evidence only; it does not fence
// concurrent legacy writers or authorize a cutover.
func Inspect(target *privatestore.InstanceStore, legacy []byte) error {
	if target == nil {
		return errors.New("instance store is required")
	}
	return inspect(target, legacy)
}

func inspect(target store, legacy []byte) error {
	raw, exists, err := target.ReadEntry(recordName, maxBytes)
	if err != nil {
		return err
	}
	if !exists {
		return ErrStagedMissing
	}
	if !bytes.Equal(raw, legacy) {
		return ErrStagedMismatch
	}
	if _, err := toolregistry.LoadSnapshot(raw); err != nil {
		return fmt.Errorf("validate staged tool grants: %w", err)
	}
	return nil
}
