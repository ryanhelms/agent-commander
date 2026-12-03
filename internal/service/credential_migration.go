package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"agentcommander.network/hostkit/argumentdigest"
	"agentcommander.network/hostkit/privatestore"
)

const credentialMigrationRecord = "worker-credentials-migration-v1.json"

// The instance store accepts at most 16 MiB per record. Each credential map
// is also limited to 16 MiB and 131,072 members, with each wrapped member at
// most 64 KiB. Larger legacy credentials require explicit migration design;
// they are never truncated.
const credentialMigrationLimit = 16 << 20
const legacyStateLimit = 64 << 20

var (
	ErrCredentialSourceMissing = errors.New("legacy service state is missing")
	ErrCredentialSourceChanged = errors.New("legacy service state changed during credential staging")
	ErrCredentialStageMismatch = errors.New("staged worker credentials differ from legacy state")
	ErrCredentialStageMissing  = errors.New("worker credentials have not been staged")
)

type credentialStage struct {
	Version  int                     `json:"version"`
	Tokens   map[string]string       `json:"tokens"`
	Receipts map[string]retryReceipt `json:"receipts"`
}

type credentialMigrationStore interface {
	ReadEntry(string, int64) ([]byte, bool, error)
	UpdateAtomic(string, int64, func([]byte, bool) ([]byte, error)) error
}

type credentialLegacySource interface {
	ReadEntry(string, int64) ([]byte, bool, error)
}

// Keep a sole error unchanged, while retaining both independent failures.
func joinLegacyClose(cause, closeErr error) error {
	if closeErr == nil {
		return cause
	}
	if cause == nil {
		return closeErr
	}
	return errors.Join(cause, closeErr)
}

func closeLegacySource(result *error, source io.Closer) {
	*result = joinLegacyClose(*result, source.Close())
}

func closeLegacyPair(status *LegacyStatePairStatus, result *error, source io.Closer) {
	closeLegacySource(result, source)
	if *result != nil {
		*status = LegacyStatePairStatus{}
	}
}

// StageLegacyWorkerCredentials copies the legacy worker token digests and
// retry receipts into one protected record. It does not alter the legacy
// source or make the copy authoritative. Existing readers and writers are
// not fenced. The caller must quiesce them and revalidate before cutover.
// A matching existing stage is an idempotent success. A changed source or an
// uncertain write requires explicit reconciliation, never legacy fallback.
// A source-close failure can be returned after a stage was written.
func StageLegacyWorkerCredentials(target *privatestore.InstanceStore, stateDir string) (resultErr error) {
	source, err := openCredentialSource(target, stateDir)
	if err != nil {
		return err
	}
	defer closeLegacySource(&resultErr, source)
	if err := stageLegacyCredentials(target, source); err != nil {
		return err
	}
	return target.CheckLegacyDirectory(source)
}

// InspectLegacyWorkerCredentials compares the protected stage with the
// credential fields in the current source. It does not check unrelated state
// changes, fence writers or establish authority.
func InspectLegacyWorkerCredentials(target *privatestore.InstanceStore, stateDir string) (resultErr error) {
	source, err := openCredentialSource(target, stateDir)
	if err != nil {
		return err
	}
	defer closeLegacySource(&resultErr, source)
	if err := inspectLegacyCredentials(target, source); err != nil {
		return err
	}
	return target.CheckLegacyDirectory(source)
}

// RecoverLegacyWorkerCredentialStage resumes only the caller-authorized,
// exact pending credential-stage transaction. It reconstructs the replacement
// from the held legacy source; the store verifies its authenticated replacement
// MAC before writing or confirming an already-written record. A changed
// source or any mismatch requires explicit reconciliation. Recovery does not
// make the stage authoritative. A source-close failure can be returned after
// recovery has completed, so an error does not imply rollback.
func RecoverLegacyWorkerCredentialStage(target *privatestore.InstanceStore, stateDir string, expected privatestore.PendingTransaction) (resultErr error) {
	if target == nil || expected.Record != credentialMigrationRecord {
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
	return recoverCredentialStage(target, stateDir, expected, source)
}

func recoverCredentialStage(target *privatestore.InstanceStore, stateDir string, expected privatestore.PendingTransaction, source *privatestore.LegacyDirectory) error {
	before, replacement, err := readLegacyCredentialSource(source)
	if err != nil {
		return err
	}
	if err := target.CheckStateDirectoryForRecovery(stateDir, expected); err != nil {
		return err
	}
	if err := target.CheckLegacyDirectoryForRecovery(source, expected); err != nil {
		return err
	}
	if err := target.RecoverWithReplacement(expected, replacement); err != nil {
		return err
	}
	if err := target.CheckStateDirectory(stateDir); err != nil {
		return err
	}
	after, _, err := readLegacyCredentialSource(source)
	if err != nil {
		return err
	}
	if !bytes.Equal(before, after) {
		return ErrCredentialSourceChanged
	}
	if err := inspectLegacyCredentials(target, source); err != nil {
		return err
	}
	return target.CheckLegacyDirectory(source)
}

func openCredentialSource(target *privatestore.InstanceStore, stateDir string) (result *privatestore.LegacyDirectory, resultErr error) {
	if target == nil {
		return nil, errors.New("instance store is required")
	}
	if err := target.CheckStateDirectory(stateDir); err != nil {
		return nil, fmt.Errorf("verify legacy state directory: %w", err)
	}
	source, err := privatestore.OpenLegacyDirectory(stateDir)
	if err != nil {
		return nil, err
	}
	transferred := false
	defer func() {
		if !transferred {
			resultErr = joinLegacyClose(resultErr, source.Close())
		}
	}()
	if err := target.CheckLegacyDirectory(source); err != nil {
		return nil, err
	}
	transferred = true
	return source, nil
}

func readLegacyCredentialSource(source credentialLegacySource) ([]byte, []byte, error) {
	raw, exists, err := source.ReadEntry("state.json", legacyStateLimit)
	if err != nil {
		return nil, nil, err
	}
	if !exists {
		return nil, nil, ErrCredentialSourceMissing
	}
	stage, err := credentialStageBytes(raw)
	return raw, stage, err
}

var errCredentialAlreadyStaged = errors.New("credentials already staged")

func stageLegacyCredentials(target credentialMigrationStore, source credentialLegacySource) error {
	before, stage, err := readLegacyCredentialSource(source)
	if err != nil {
		return err
	}
	err = target.UpdateAtomic(credentialMigrationRecord, credentialMigrationLimit, func(old []byte, exists bool) ([]byte, error) {
		if exists {
			if bytes.Equal(old, stage) {
				return nil, errCredentialAlreadyStaged
			}
			return nil, ErrCredentialStageMismatch
		}
		return stage, nil
	})
	if err != nil && !errors.Is(err, errCredentialAlreadyStaged) {
		return err
	}
	after, _, err := readLegacyCredentialSource(source)
	if err != nil {
		return err
	}
	if !bytes.Equal(before, after) {
		return ErrCredentialSourceChanged
	}
	return nil
}

func inspectLegacyCredentials(target credentialMigrationStore, source credentialLegacySource) error {
	_, expected, err := readLegacyCredentialSource(source)
	if err != nil {
		return err
	}
	got, exists, err := target.ReadEntry(credentialMigrationRecord, credentialMigrationLimit)
	if err != nil {
		return err
	}
	if !exists {
		return ErrCredentialStageMissing
	}
	if !bytes.Equal(got, expected) {
		return ErrCredentialStageMismatch
	}
	// Compare the credential projection again after reading the target.
	// Unrelated legacy state may change without invalidating this inspection.
	_, after, err := readLegacyCredentialSource(source)
	if err != nil {
		return err
	}
	if !bytes.Equal(expected, after) {
		return ErrCredentialSourceChanged
	}
	return nil
}

func credentialStageBytes(raw []byte) ([]byte, error) {
	if err := validateCredentialSource(raw); err != nil {
		return nil, err
	}
	var s service
	s.registerCredentials()
	if err := s.state.restore(raw); err != nil {
		return nil, fmt.Errorf("decode legacy service state: %w", err)
	}
	// service.load also normalizes absent/null credential maps to empty maps.
	if s.credentials.Tokens == nil {
		s.credentials.Tokens = make(map[string]string)
	}
	if s.credentials.Receipts == nil {
		s.credentials.Receipts = make(map[string]retryReceipt)
	}
	stage, err := json.Marshal(credentialStage{1, s.credentials.Tokens, s.credentials.Receipts})
	if err != nil || len(stage) > credentialMigrationLimit {
		return nil, errors.New("legacy credential stage exceeds its limit or cannot be encoded")
	}
	return stage, nil
}

// scanLegacyTypedObject rejects ambiguous keys at this typed object level.
// It leaves member values to its visitor so large opaque values need not fit
// the per-member canonical profile. The visitor must not mutate raw bytes.
func scanLegacyTypedObject(raw []byte, maxBytes int, visit func(string, json.RawMessage) error) error {
	return scanLegacyTypedObjectLimited(raw, maxBytes, 0, visit)
}

// A positive maxKeyBytes bounds encoded key work before case-fold comparisons.
// Zero preserves the original scanner's limit and behavior.
func scanLegacyTypedObjectLimited(raw []byte, maxBytes, maxKeyBytes int, visit func(string, json.RawMessage) error) error {
	if len(raw) > maxBytes {
		return errors.New("legacy state exceeds validation limit")
	}
	if !utf8.Valid(raw) {
		return errors.New("legacy state contains invalid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return errors.New("legacy state must be an object")
	}
	var keys []string
	for dec.More() {
		// Bound the pairwise Unicode case-fold comparisons before reading a
		// new member. Ordinary Commander state has far fewer top-level fields.
		if len(keys) == 512 {
			return errors.New("legacy state has too many top-level fields")
		}
		start := dec.InputOffset()
		token, err := dec.Token()
		if err != nil {
			return errors.New("invalid legacy state key")
		}
		key, ok := token.(string)
		if !ok {
			return errors.New("invalid legacy state key")
		}
		keyBytes := raw[start:dec.InputOffset()]
		quote := bytes.IndexByte(keyBytes, '"')
		if quote < 0 {
			return errors.New("invalid legacy state key")
		}
		if maxKeyBytes > 0 && len(keyBytes)-quote > maxKeyBytes {
			return errors.New("legacy state key exceeds validation limit")
		}
		keyObject := append([]byte{'{'}, keyBytes[quote:]...)
		keyObject = append(keyObject, ':', '0', '}')
		if _, err := argumentdigest.CanonicalV1(keyObject); err != nil {
			return errors.New("ambiguous legacy state key")
		}
		for _, previous := range keys {
			if strings.EqualFold(previous, key) {
				return errors.New("duplicate legacy state key")
			}
		}
		keys = append(keys, key)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return errors.New("invalid legacy state value")
		}
		if visit != nil {
			if err := visit(key, value); err != nil {
				return err
			}
		}
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') {
		return errors.New("invalid legacy state object")
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected data after legacy state")
	}
	return nil
}

// Reject ambiguous outer keys and validate security-bearing objects with the
// shared strict JSON parser. Legacy service decoding remains unchanged.
func validateCredentialSource(raw []byte) error {
	return scanLegacyTypedObject(raw, legacyStateLimit, func(key string, value json.RawMessage) error {
		if (strings.EqualFold(key, "tokens") || strings.EqualFold(key, "receipts")) && !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			if err := argumentdigest.ValidateObjectMembersV1(value); err != nil {
				return errors.New("ambiguous legacy credential fields")
			}
		}
		return nil
	})
}
