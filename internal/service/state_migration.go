package service

import (
	"bytes"
	"errors"

	"agentcommander.network/hostkit/privatestore"
)

// The record name supplies the version; its complete contents are the exact
// original state.json bytes, without JSON framing or re-encoding.
const serviceStateMigrationRecord = "service-state-migration-v1.json"
const serviceStateMigrationLimit = 16 << 20

var (
	ErrServiceStateSourceMissing = errors.New("legacy service state is missing")
	ErrServiceStateSourceChanged = errors.New("legacy service state changed during staging")
	ErrServiceStateStageMismatch = errors.New("staged service state differs from legacy state")
	ErrServiceStateStageMissing  = errors.New("service state has not been staged")
	errServiceStateAlreadyStaged = errors.New("service state already staged")
)

// StageLegacyServiceState preserves one bounded legacy core snapshot in the
// enrolled protected store. It neither fences existing writers nor makes the
// copy authoritative. A failure after the write can leave a staged record.
func StageLegacyServiceState(target *privatestore.InstanceStore, stateDir string) (resultErr error) {
	source, err := openCredentialSource(target, stateDir)
	if err != nil {
		return err
	}
	defer closeLegacySource(&resultErr, source)
	if err := stageLegacyServiceState(target, source); err != nil {
		return err
	}
	if err := target.CheckStateDirectory(stateDir); err != nil {
		return err
	}
	return target.CheckLegacyDirectory(source)
}

// InspectLegacyServiceState compares exact source and staged bytes. It is not
// a writer fence or a decision to adopt the snapshot.
func InspectLegacyServiceState(target *privatestore.InstanceStore, stateDir string) (resultErr error) {
	source, err := openCredentialSource(target, stateDir)
	if err != nil {
		return err
	}
	defer closeLegacySource(&resultErr, source)
	if err := inspectLegacyServiceState(target, source); err != nil {
		return err
	}
	if err := target.CheckStateDirectory(stateDir); err != nil {
		return err
	}
	return target.CheckLegacyDirectory(source)
}

// RecoverLegacyServiceStateStage recovers only an independently authorized
// pending operation for this record. It does not authorize future use. A
// source-close failure can be returned after recovery has completed.
func RecoverLegacyServiceStateStage(target *privatestore.InstanceStore, stateDir string, expected privatestore.PendingTransaction) (resultErr error) {
	if target == nil || expected.Record != serviceStateMigrationRecord {
		return privatestore.ErrTransactionIdentityMismatch
	}
	if err := target.CheckStateDirectoryForRecovery(stateDir, expected); err != nil {
		return err
	}
	source, err := privatestore.OpenLegacyDirectory(stateDir)
	if err != nil {
		return err
	}
	defer closeLegacySource(&resultErr, source)
	if err := target.CheckLegacyDirectoryForRecovery(source, expected); err != nil {
		return err
	}
	before, err := readLegacyServiceState(source)
	if err != nil {
		return err
	}
	if err := target.CheckStateDirectoryForRecovery(stateDir, expected); err != nil {
		return err
	}
	if err := target.CheckLegacyDirectoryForRecovery(source, expected); err != nil {
		return err
	}
	if err := target.RecoverWithReplacement(expected, before); err != nil {
		return err
	}
	if err := target.CheckStateDirectory(stateDir); err != nil {
		return err
	}
	after, err := readLegacyServiceState(source)
	if err != nil {
		return err
	}
	if !bytes.Equal(before, after) {
		return ErrServiceStateSourceChanged
	}
	if err := inspectLegacyServiceState(target, source); err != nil {
		return err
	}
	return target.CheckLegacyDirectory(source)
}

func readLegacyServiceState(source credentialLegacySource) ([]byte, error) {
	raw, exists, err := source.ReadEntry("state.json", serviceStateMigrationLimit)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrServiceStateSourceMissing
	}
	if len(raw) > serviceStateMigrationLimit {
		return nil, errors.New("legacy service state exceeds staging limit")
	}
	if err := validateCredentialSource(raw); err != nil {
		return nil, errors.New("legacy service state cannot be staged")
	}
	var candidate service
	candidate.registerBuiltInState(nil)
	if err := candidate.state.restore(raw); err != nil {
		return nil, errors.New("legacy service state cannot be decoded")
	}
	if !candidate.validStagedStartupShape() {
		return nil, errors.New("legacy service state has an invalid startup shape")
	}
	return raw, nil
}

// Startup dereferences these records while repairing projects, retiring tool
// approvals and recovering runs. Validate their shape without performing any
// recovery, filesystem access or launch. This is not a full state-integrity
// check and does not establish that references or permissions are valid.
func (s *service) validStagedStartupShape() bool {
	for _, project := range s.agentsState().Projects {
		if project == nil {
			return false
		}
	}
	for _, run := range s.agentsState().Runs {
		if run == nil {
			return false
		}
		for _, worker := range run.Workers {
			if worker == nil {
				return false
			}
		}
		for _, request := range run.Requests {
			if request == nil {
				return false
			}
		}
		for _, integration := range run.Integrations {
			if integration == nil {
				return false
			}
		}
	}
	return true
}

func stageLegacyServiceState(target credentialMigrationStore, source credentialLegacySource) error {
	before, err := readLegacyServiceState(source)
	if err != nil {
		return err
	}
	err = target.UpdateAtomic(serviceStateMigrationRecord, serviceStateMigrationLimit, func(old []byte, exists bool) ([]byte, error) {
		if exists {
			if bytes.Equal(old, before) {
				return nil, errServiceStateAlreadyStaged
			}
			return nil, ErrServiceStateStageMismatch
		}
		return before, nil
	})
	if err != nil && !errors.Is(err, errServiceStateAlreadyStaged) {
		return err
	}
	after, err := readLegacyServiceState(source)
	if err != nil {
		return err
	}
	if !bytes.Equal(before, after) {
		return ErrServiceStateSourceChanged
	}
	return nil
}

func inspectLegacyServiceState(target credentialMigrationStore, source credentialLegacySource) error {
	before, err := readLegacyServiceState(source)
	if err != nil {
		return err
	}
	got, exists, err := target.ReadEntry(serviceStateMigrationRecord, serviceStateMigrationLimit)
	if err != nil {
		return err
	}
	if !exists {
		return ErrServiceStateStageMissing
	}
	if !bytes.Equal(got, before) {
		return ErrServiceStateStageMismatch
	}
	after, err := readLegacyServiceState(source)
	if err != nil {
		return err
	}
	if !bytes.Equal(before, after) {
		return ErrServiceStateSourceChanged
	}
	return nil
}
