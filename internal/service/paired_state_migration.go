package service

import (
	"bytes"
	"encoding/binary"
	"errors"

	"agentcommander.network/hostkit/privatestore"
)

const pairedStateMigrationRecord = "service-workspace-migration-v1.bin"
const pairedStateHeaderSize = 8 + 1 + 8 + 8
const pairedStateMagic = "ACPAIR01"

const LegacyCrossReferencesUnavailable = "unavailable"

// LegacyStatePairStatus describes the captured bytes, not an authorization or
// a guarantee of a simultaneous snapshot. CrossReferences covers only the
// captured project/run references described by classifyLegacyReferences.
type LegacyStatePairStatus struct {
	WorkspaceSectionPresent bool
	CrossReferences         string
}

var (
	ErrLegacyPairSourceChanged = errors.New("legacy service or workspace state changed during staging")
	ErrLegacyPairStageMismatch = errors.New("staged service and workspace state differs from legacy state")
	ErrLegacyPairStageMissing  = errors.New("service and workspace state has not been staged")
	errLegacyPairAlreadyStaged = errors.New("service and workspace state already staged")
)

type pairedLegacySource interface {
	credentialLegacySource
	ReadNestedEntry([]string, string, int64) ([]byte, bool, error)
}

// StageLegacyServiceWorkspaceState stores both source documents in a single
// non-authoritative protected record. Existing legacy writers are not fenced;
// a failure after the write can leave the stage present.
func StageLegacyServiceWorkspaceState(target *privatestore.InstanceStore, stateDir string) (result LegacyStatePairStatus, resultErr error) {
	source, err := openCredentialSource(target, stateDir)
	if err != nil {
		return LegacyStatePairStatus{}, err
	}
	defer closeLegacyPair(&result, &resultErr, source)
	status, err := stageLegacyStatePair(target, source)
	if err != nil {
		return LegacyStatePairStatus{}, err
	}
	if err := target.CheckStateDirectory(stateDir); err != nil {
		return LegacyStatePairStatus{}, err
	}
	if err := target.CheckLegacyDirectory(source); err != nil {
		return LegacyStatePairStatus{}, err
	}
	return status, nil
}

// InspectLegacyServiceWorkspaceState compares the protected bytes to the two
// current sources. It does not make them current authority or fence writers.
func InspectLegacyServiceWorkspaceState(target *privatestore.InstanceStore, stateDir string) (result LegacyStatePairStatus, resultErr error) {
	source, err := openCredentialSource(target, stateDir)
	if err != nil {
		return LegacyStatePairStatus{}, err
	}
	defer closeLegacyPair(&result, &resultErr, source)
	status, err := inspectLegacyStatePair(target, source)
	if err != nil {
		return LegacyStatePairStatus{}, err
	}
	if err := target.CheckStateDirectory(stateDir); err != nil {
		return LegacyStatePairStatus{}, err
	}
	if err := target.CheckLegacyDirectory(source); err != nil {
		return LegacyStatePairStatus{}, err
	}
	return status, nil
}

// RecoverLegacyServiceWorkspaceStateStage recovers only the independently
// authorized exact pending transaction for this paired staging record. A
// source-close failure can be returned after recovery has completed.
func RecoverLegacyServiceWorkspaceStateStage(target *privatestore.InstanceStore, stateDir string, expected privatestore.PendingTransaction) (result LegacyStatePairStatus, resultErr error) {
	if target == nil || expected.Record != pairedStateMigrationRecord {
		return LegacyStatePairStatus{}, privatestore.ErrTransactionIdentityMismatch
	}
	if err := target.CheckStateDirectoryForRecovery(stateDir, expected); err != nil {
		return LegacyStatePairStatus{}, err
	}
	source, err := privatestore.OpenLegacyDirectory(stateDir)
	if err != nil {
		return LegacyStatePairStatus{}, err
	}
	defer closeLegacyPair(&result, &resultErr, source)
	if err := target.CheckLegacyDirectoryForRecovery(source, expected); err != nil {
		return LegacyStatePairStatus{}, err
	}
	before, status, err := readLegacyStatePair(source)
	if err != nil {
		return LegacyStatePairStatus{}, err
	}
	if err := target.CheckStateDirectoryForRecovery(stateDir, expected); err != nil {
		return LegacyStatePairStatus{}, err
	}
	if err := target.CheckLegacyDirectoryForRecovery(source, expected); err != nil {
		return LegacyStatePairStatus{}, err
	}
	if err := target.RecoverWithReplacement(expected, before); err != nil {
		return LegacyStatePairStatus{}, err
	}
	if err := target.CheckStateDirectory(stateDir); err != nil {
		return LegacyStatePairStatus{}, err
	}
	after, _, err := readLegacyStatePair(source)
	if err != nil {
		return LegacyStatePairStatus{}, err
	}
	if !bytes.Equal(before, after) {
		return LegacyStatePairStatus{}, ErrLegacyPairSourceChanged
	}
	if _, err := inspectLegacyStatePair(target, source); err != nil {
		return LegacyStatePairStatus{}, err
	}
	if err := target.CheckLegacyDirectory(source); err != nil {
		return LegacyStatePairStatus{}, err
	}
	return status, nil
}

func readLegacyStatePair(source pairedLegacySource) ([]byte, LegacyStatePairStatus, error) {
	core, err := readLegacyServiceState(source)
	if err != nil {
		return nil, LegacyStatePairStatus{}, err
	}
	section, exists, err := source.ReadNestedEntry([]string{"plugin-state", "commander.workspaces"}, workspaceSectionID+".json", serviceStateMigrationLimit)
	if err != nil {
		return nil, LegacyStatePairStatus{}, err
	}
	var workspace *workspaceDocument
	if exists {
		value, err := validateWorkspaceMigrationDocument(section)
		if err != nil {
			return nil, LegacyStatePairStatus{}, err
		}
		workspace = &value
	}
	framed, err := encodeLegacyStatePair(core, section, exists)
	if err != nil {
		return nil, LegacyStatePairStatus{}, err
	}
	return framed, LegacyStatePairStatus{WorkspaceSectionPresent: exists, CrossReferences: classifyLegacyReferences(core, workspace)}, nil
}

// A fixed header holds the magic, presence flag and two big-endian lengths.
// The payloads are the exact source bytes and the total must fit one record.
func encodeLegacyStatePair(core, section []byte, exists bool) ([]byte, error) {
	if !exists && len(section) != 0 || len(core) > serviceStateMigrationLimit-pairedStateHeaderSize || len(section) > serviceStateMigrationLimit-pairedStateHeaderSize-len(core) {
		return nil, errors.New("paired legacy state exceeds staging limit or is invalid")
	}
	frame := make([]byte, pairedStateHeaderSize+len(core)+len(section))
	copy(frame, pairedStateMagic)
	if exists {
		frame[8] = 1
	}
	binary.BigEndian.PutUint64(frame[9:17], uint64(len(core)))
	binary.BigEndian.PutUint64(frame[17:25], uint64(len(section)))
	copy(frame[pairedStateHeaderSize:], core)
	copy(frame[pairedStateHeaderSize+len(core):], section)
	return frame, nil
}

func stageLegacyStatePair(target credentialMigrationStore, source pairedLegacySource) (LegacyStatePairStatus, error) {
	before, status, err := readLegacyStatePair(source)
	if err != nil {
		return LegacyStatePairStatus{}, err
	}
	err = target.UpdateAtomic(pairedStateMigrationRecord, serviceStateMigrationLimit, func(old []byte, exists bool) ([]byte, error) {
		if exists {
			if bytes.Equal(old, before) {
				return nil, errLegacyPairAlreadyStaged
			}
			return nil, ErrLegacyPairStageMismatch
		}
		return before, nil
	})
	if err != nil && !errors.Is(err, errLegacyPairAlreadyStaged) {
		return LegacyStatePairStatus{}, err
	}
	after, _, err := readLegacyStatePair(source)
	if err != nil {
		return LegacyStatePairStatus{}, err
	}
	if !bytes.Equal(before, after) {
		return LegacyStatePairStatus{}, ErrLegacyPairSourceChanged
	}
	return status, nil
}

func inspectLegacyStatePair(target credentialMigrationStore, source pairedLegacySource) (LegacyStatePairStatus, error) {
	before, status, err := readLegacyStatePair(source)
	if err != nil {
		return LegacyStatePairStatus{}, err
	}
	got, exists, err := target.ReadEntry(pairedStateMigrationRecord, serviceStateMigrationLimit)
	if err != nil {
		return LegacyStatePairStatus{}, err
	}
	if !exists {
		return LegacyStatePairStatus{}, ErrLegacyPairStageMissing
	}
	if !bytes.Equal(got, before) {
		return LegacyStatePairStatus{}, ErrLegacyPairStageMismatch
	}
	after, _, err := readLegacyStatePair(source)
	if err != nil {
		return LegacyStatePairStatus{}, err
	}
	if !bytes.Equal(before, after) {
		return LegacyStatePairStatus{}, ErrLegacyPairSourceChanged
	}
	return status, nil
}
