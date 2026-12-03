//go:build darwin || linux

package privatestore

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

var ErrTransactionRecoveryRequired = errors.New("instance store transaction requires recovery")
var ErrTransactionConflict = errors.New("instance store transaction conflicts with current record")
var ErrTransactionIdentityMismatch = errors.New("pending transaction identity mismatch")

const transactionFile = ".transaction"
const transactionLimit = 4096
const instanceRecordLimit = 16 << 20

type transactionBody struct {
	Version      int    `json:"version"`
	InstanceID   string `json:"instance_id"`
	OperationID  string `json:"operation_id"`
	Record       string `json:"record"`
	MaxBytes     int64  `json:"max_bytes"`
	BeforeExists bool   `json:"before_exists"`
	BeforeMAC    string `json:"before_mac"`
	AfterMAC     string `json:"after_mac"`
}

type transactionEnvelope struct {
	Body           transactionBody `json:"body"`
	Authentication string          `json:"authentication"`
}

// PendingTransaction is the authenticated identity a caller must authorize
// before recovery. It contains no record contents or authentication material.
type PendingTransaction struct {
	InstanceID  string `json:"instance_id"`
	Record      string `json:"record"`
	OperationID string `json:"operation_id"`
}

func transactionIdentity(body transactionBody) PendingTransaction {
	return PendingTransaction{InstanceID: body.InstanceID, Record: body.Record, OperationID: body.OperationID}
}

// InstanceStore is an opaque, journal-enforced owner-local store. Record names
// use canonical lowercase ASCII; assigning distinct names to feature owners
// remains the service composition root's responsibility. Pending transactions
// deny all record reads and writes until explicit recovery.
// It does not enforce current authorization or isolate same-UID workers.
type InstanceStore struct {
	mu                sync.Mutex
	dir               *Directory
	key               []byte
	id                string
	uncertain         bool
	uncertainIdentity PendingTransaction
	checkpoint        func(string) error // fault injection; nil in production
}

func newInstanceStore(dir *Directory) (*InstanceStore, error) {
	id, key, err := loadInstanceStoreIdentity(dir.ReadEntry, dir.Close)
	if err != nil {
		return nil, err
	}
	return &InstanceStore{dir: dir, key: key, id: id}, nil
}

// closeWithCause closes one owned resource and preserves both errors when the
// operation and close fail. A sole error is returned unchanged.
func closeWithCause(cause error, closeResource func() error) error {
	closeErr := closeResource()
	if cause == nil {
		return closeErr
	}
	if closeErr == nil {
		return cause
	}
	return errors.Join(cause, closeErr)
}

// loadInstanceStoreIdentity transfers the read key and directory ownership to
// its caller on success. On failure it clears any returned key buffer and
// closes the directory, preserving a separately returned close error.
func loadInstanceStoreIdentity(read func(string, int64) ([]byte, bool, error), closeDirectory func() error) (string, []byte, error) {
	fail := func(cause error) (string, []byte, error) {
		return "", nil, closeWithCause(cause, closeDirectory)
	}
	markerBytes, exists, err := read(instanceMarker, 1024)
	if err != nil || !exists {
		if err != nil {
			return fail(err)
		}
		return fail(ErrInstanceStoreRecoveryRequired)
	}
	var marker storeMarker
	if err := decodeCanonical(markerBytes, &marker); err != nil || !validInstanceID(marker.InstanceID) {
		return fail(ErrInstanceStoreRecoveryRequired)
	}
	key, exists, err := read(instanceKey, 32)
	if err != nil || !exists || len(key) != 32 {
		clear(key)
		if err != nil {
			return fail(err)
		}
		return fail(ErrInstanceStoreRecoveryRequired)
	}
	return marker.InstanceID, key, nil
}

func (s *InstanceStore) Close() error {
	if s == nil {
		return errors.New("instance store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir == nil {
		return errors.New("instance store is closed")
	}
	err := s.dir.Close()
	s.dir = nil
	for i := range s.key {
		s.key[i] = 0
	}
	s.key = nil
	return err
}

// InstanceID returns the registry-bound service instance identity while the
// held store, marker, state-directory identity and key remain valid and no
// transaction needs recovery. It is not a verified caller or policy decision.
// Registry or policy changes made after opening still require a separate
// current-authority check by the service.
func (s *InstanceStore) InstanceID() (string, error) {
	if s == nil {
		return "", errors.New("instance store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir == nil {
		return "", errors.New("instance store is closed")
	}
	s.dir.mu.Lock()
	defer s.dir.mu.Unlock()
	if err := s.requireNoTransactionLocked(); err != nil {
		return "", err
	}
	if !validInstanceID(s.id) {
		return "", ErrInstanceStoreRecoveryRequired
	}
	return s.id, nil
}

// CheckStateDirectory verifies that path names the service state directory
// this store was enrolled for. The held directory identity and repository
// placement are checked again. This does not grant access or fence other
// processes from changing legacy data after the check.
func (s *InstanceStore) CheckStateDirectory(path string) error {
	if s == nil {
		return errors.New("instance store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir == nil {
		return errors.New("instance store is closed")
	}
	s.dir.mu.Lock()
	defer s.dir.mu.Unlock()
	if err := s.requireNoTransactionLocked(); err != nil {
		return err
	}
	return s.checkStateDirectoryLocked(path)
}

// CheckStateDirectoryForRecovery verifies the enrolled state directory while
// an exact authenticated transaction is pending. It neither authorizes nor
// performs recovery; Recover and RecoverWithReplacement recheck the pending
// identity and replacement independently. A missing or ambiguous intent fails
// closed. Like CheckStateDirectory, it does not fence legacy writers.
func (s *InstanceStore) CheckStateDirectoryForRecovery(path string, expected PendingTransaction) error {
	if s == nil {
		return errors.New("instance store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir == nil {
		return errors.New("instance store is closed")
	}
	s.dir.mu.Lock()
	defer s.dir.mu.Unlock()
	if err := s.verifyPendingIdentityLocked(expected); err != nil {
		return err
	}
	return s.checkStateDirectoryLocked(path)
}

// verifyPendingIdentityLocked requires both the instance and directory locks.
func (s *InstanceStore) verifyPendingIdentityLocked(expected PendingTransaction) error {
	if err := s.verifyKeyLocked(); err != nil {
		return err
	}
	raw, exists, err := s.dir.readLocked(transactionFile, transactionLimit)
	if err != nil {
		return err
	}
	if !exists {
		return ErrTransactionRecoveryRequired
	}
	body, err := s.decodeIntent(raw)
	if err != nil {
		return err
	}
	if !validPendingIdentity(expected, s.id) || expected != transactionIdentity(body) || s.uncertain && expected != s.uncertainIdentity {
		return ErrTransactionIdentityMismatch
	}
	return nil
}

func (s *InstanceStore) checkStateDirectoryLocked(path string) error {
	if len(s.dir.extra) != 1 {
		return ErrInstanceIdentityUnavailable
	}
	canonical, _, candidate, err := openInstanceIdentity(path)
	if err != nil {
		return err
	}
	defer candidate.Close()
	if err := verifyInstancePath(canonical, candidate); err != nil {
		return err
	}
	current, err := candidate.Stat()
	if err != nil {
		return err
	}
	enrolled, err := s.dir.extra[0].Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(current, enrolled) {
		return ErrInstanceReplaced
	}
	return s.dir.validate()
}

func validInstanceRecord(name string, maxBytes int64) bool {
	if len(name) == 0 || len(name) > 128 || maxBytes < 0 || maxBytes > instanceRecordLimit {
		return false
	}
	for i, char := range name {
		if char >= 'a' && char <= 'z' || char >= '0' && char <= '9' {
			continue
		}
		if i > 0 && (char == '.' || char == '_' || char == '-') {
			continue
		}
		return false
	}
	return !strings.EqualFold(name, instanceMarker)
}

func (s *InstanceStore) ReadEntry(name string, maxBytes int64) ([]byte, bool, error) {
	if s == nil {
		return nil, false, errors.New("instance store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir == nil {
		return nil, false, errors.New("instance store is closed")
	}
	if !validInstanceRecord(name, maxBytes) {
		return nil, false, errors.New("invalid instance record or size")
	}
	s.dir.mu.Lock()
	defer s.dir.mu.Unlock()
	if err := s.requireNoTransactionLocked(); err != nil {
		return nil, false, err
	}
	return s.dir.readLocked(name, maxBytes)
}

// UpdateAtomic journals a bounded record update before changing the target.
// The callback must be pure, must not re-enter this store and must respect
// caller lock ordering. Current authorization is the caller's responsibility.
func (s *InstanceStore) UpdateAtomic(name string, maxBytes int64, update func([]byte, bool) ([]byte, error)) error {
	if s == nil {
		return errors.New("instance store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir == nil {
		return errors.New("instance store is closed")
	}
	if !validInstanceRecord(name, maxBytes) || update == nil {
		return errors.New("invalid instance record, size or callback")
	}
	s.dir.mu.Lock()
	defer s.dir.mu.Unlock()
	if err := s.requireNoTransactionLocked(); err != nil {
		return err
	}
	before, exists, err := s.dir.readLocked(name, maxBytes)
	if err != nil {
		return err
	}
	beforeMAC := s.recordMAC(name, exists, before)
	after, err := update(before, exists)
	if err != nil {
		return err
	}
	if int64(len(after)) > maxBytes || maxBytes == math.MaxInt64 {
		return errors.New("instance record exceeds size limit")
	}
	// Freeze callback output before authenticating and persisting it.
	after = bytes.Clone(after)
	op, err := newInstanceID()
	if err != nil {
		return err
	}
	body := transactionBody{1, s.id, op, name, maxBytes, exists, beforeMAC, s.recordMAC(name, true, after)}
	raw, err := s.encodeIntent(body)
	if err != nil {
		return err
	}
	if err := s.dir.writeAtomicLocked(transactionFile, raw); err != nil {
		if errors.Is(err, ErrWriteUncertain) {
			s.uncertain = true
			s.uncertainIdentity = transactionIdentity(body)
		}
		return err
	}
	if err := s.testCheckpoint("intent"); err != nil {
		return err
	}
	if err := s.dir.writeAtomicLocked(name, after); err != nil {
		return errors.Join(ErrTransactionRecoveryRequired, err)
	}
	if err := s.testCheckpoint("record"); err != nil {
		return err
	}
	return s.clearIntentLocked(raw)
}

// Pending returns the HMAC-verified identity of the pending transaction, if
// any. A caller must independently authorize that exact identity before
// recovery. An absent intent establishes storage consistency only; an
// external admission/replay mechanism must account for attempts whose intent
// never became durable, including attempted revocations.
func (s *InstanceStore) Pending() (PendingTransaction, bool, error) {
	if s == nil {
		return PendingTransaction{}, false, errors.New("instance store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir == nil {
		return PendingTransaction{}, false, errors.New("instance store is closed")
	}
	s.dir.mu.Lock()
	defer s.dir.mu.Unlock()
	if err := s.verifyKeyLocked(); err != nil {
		return PendingTransaction{}, false, err
	}
	raw, exists, err := s.dir.readLocked(transactionFile, transactionLimit)
	if err != nil {
		return PendingTransaction{}, false, err
	}
	if !exists {
		if !s.uncertain {
			return PendingTransaction{}, false, nil
		}
		if !validPendingIdentity(s.uncertainIdentity, s.id) {
			return PendingTransaction{}, false, ErrTransactionRecoveryRequired
		}
		return s.uncertainIdentity, true, nil
	}
	body, err := s.decodeIntent(raw)
	if err != nil {
		return PendingTransaction{}, false, err
	}
	identity := transactionIdentity(body)
	if s.uncertain && s.uncertainIdentity != identity {
		return PendingTransaction{}, false, ErrTransactionRecoveryRequired
	}
	return identity, true, nil
}

func validPendingIdentity(id PendingTransaction, instanceID string) bool {
	return id.InstanceID == instanceID && validInstanceID(id.InstanceID) && validInstanceID(id.OperationID) && validInstanceRecord(id.Record, 0)
}

// Recover confirms a pending transaction only if the stored record matches the
// intended replacement. A mismatch is left pending and must not grant access.
// This syncs under ordinary OS fsync semantics; current policy must be checked
// by the consumer after recovery.
func (s *InstanceStore) Recover(expected PendingTransaction) error {
	if s == nil {
		return errors.New("instance store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir == nil {
		return errors.New("instance store is closed")
	}
	s.dir.mu.Lock()
	defer s.dir.mu.Unlock()
	if err := s.verifyKeyLocked(); err != nil {
		return err
	}
	raw, exists, err := s.dir.readLocked(transactionFile, transactionLimit)
	if err != nil {
		return err
	}
	if !exists {
		if s.uncertain {
			if !validPendingIdentity(expected, s.id) || expected != s.uncertainIdentity {
				return ErrTransactionIdentityMismatch
			}
			if err := s.dir.dirs[len(s.dir.dirs)-1].Sync(); err != nil {
				return err
			}
			if err := s.dir.validate(); err != nil {
				return err
			}
			s.uncertain = false
			s.uncertainIdentity = PendingTransaction{}
			return nil
		}
		return ErrTransactionRecoveryRequired
	}
	body, err := s.decodeIntent(raw)
	if err != nil {
		return err
	}
	if !validPendingIdentity(expected, s.id) || expected != transactionIdentity(body) || s.uncertain && expected != s.uncertainIdentity {
		return ErrTransactionIdentityMismatch
	}
	current, present, err := s.dir.readLocked(body.Record, body.MaxBytes)
	if err != nil {
		return err
	}
	if !present || !hmac.Equal([]byte(s.recordMAC(body.Record, true, current)), []byte(body.AfterMAC)) {
		return ErrTransactionConflict
	}
	if err := s.dir.confirmEntryLocked(body.Record, body.MaxBytes); err != nil {
		return err
	}
	return s.clearIntentLocked(raw)
}

// RecoverWithReplacement explicitly resumes an interrupted transaction only
// when the supplied replacement matches the authenticated pending intent and
// the current record is either the before state or the intended replacement.
// The caller must independently authorize this action.
func (s *InstanceStore) RecoverWithReplacement(expected PendingTransaction, replacement []byte) error {
	if s == nil {
		return errors.New("instance store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir == nil {
		return errors.New("instance store is closed")
	}
	if len(replacement) > instanceRecordLimit {
		return errors.New("instance record exceeds size limit")
	}
	s.dir.mu.Lock()
	defer s.dir.mu.Unlock()
	if err := s.verifyKeyLocked(); err != nil {
		return err
	}
	raw, exists, err := s.dir.readLocked(transactionFile, transactionLimit)
	if err != nil {
		return err
	}
	if !exists {
		return ErrTransactionRecoveryRequired
	}
	body, err := s.decodeIntent(raw)
	if err != nil {
		return err
	}
	if !validPendingIdentity(expected, s.id) || expected != transactionIdentity(body) || s.uncertain && expected != s.uncertainIdentity {
		return ErrTransactionIdentityMismatch
	}
	if int64(len(replacement)) > body.MaxBytes {
		return ErrTransactionConflict
	}
	replacement = bytes.Clone(replacement)
	if !hmac.Equal([]byte(s.recordMAC(body.Record, true, replacement)), []byte(body.AfterMAC)) {
		return ErrTransactionConflict
	}
	current, present, err := s.dir.readLocked(body.Record, body.MaxBytes)
	if err != nil {
		return err
	}
	if present && hmac.Equal([]byte(s.recordMAC(body.Record, true, current)), []byte(body.AfterMAC)) {
		// The write reached the destination before interruption; authenticate
		// the caller's exact replacement before confirming its durability.
	} else {
		if present != body.BeforeExists || !hmac.Equal([]byte(s.recordMAC(body.Record, present, current)), []byte(body.BeforeMAC)) {
			return ErrTransactionConflict
		}
		if err := s.dir.writeAtomicLocked(body.Record, replacement); err != nil {
			return errors.Join(ErrTransactionRecoveryRequired, err)
		}
	}
	if err := s.dir.confirmEntryLocked(body.Record, body.MaxBytes); err != nil {
		return err
	}
	return s.clearIntentLocked(raw)
}

func (s *InstanceStore) requireNoTransactionLocked() error {
	if s.uncertain {
		return ErrTransactionRecoveryRequired
	}
	if err := s.verifyKeyLocked(); err != nil {
		return err
	}
	_, exists, err := s.dir.readLocked(transactionFile, transactionLimit)
	if err != nil {
		return err
	}
	if exists {
		return ErrTransactionRecoveryRequired
	}
	return nil
}

func (s *InstanceStore) verifyKeyLocked() error {
	key, exists, err := s.dir.readLocked(instanceKey, 32)
	if err != nil {
		return err
	}
	if !exists || !hmac.Equal(key, s.key) {
		return ErrInstanceStoreRecoveryRequired
	}
	return nil
}

func (s *InstanceStore) clearIntentLocked(expected []byte) error {
	current, exists, err := s.dir.readLocked(transactionFile, transactionLimit)
	if err != nil {
		return err
	}
	if !exists || !bytes.Equal(current, expected) {
		return ErrTransactionConflict
	}
	body, err := s.decodeIntent(expected)
	if err != nil {
		return err
	}
	identity := transactionIdentity(body)
	if err := unix.Unlinkat(int(s.dir.dirs[len(s.dir.dirs)-1].Fd()), transactionFile, 0); err != nil {
		s.uncertain = true
		s.uncertainIdentity = identity
		return errors.Join(ErrWriteUncertain, err)
	}
	if err := s.testCheckpoint("clear"); err != nil {
		s.uncertain = true
		s.uncertainIdentity = identity
		return err
	}
	if err := s.dir.dirs[len(s.dir.dirs)-1].Sync(); err != nil {
		s.uncertain = true
		s.uncertainIdentity = identity
		return errors.Join(ErrWriteUncertain, err)
	}
	if err := s.dir.validate(); err != nil {
		s.uncertain = true
		s.uncertainIdentity = identity
		return errors.Join(ErrWriteUncertain, err)
	}
	s.uncertain = false
	s.uncertainIdentity = PendingTransaction{}
	return nil
}

func (s *InstanceStore) testCheckpoint(stage string) error {
	if s.checkpoint != nil {
		if err := s.checkpoint(stage); err != nil {
			return errors.Join(ErrWriteUncertain, err)
		}
	}
	return nil
}

func (s *InstanceStore) mac(domain string, values ...[]byte) string {
	h := hmac.New(sha256.New, s.key)
	all := append([][]byte{[]byte(domain), []byte(s.id)}, values...)
	var size [8]byte
	for _, value := range all {
		binary.BigEndian.PutUint64(size[:], uint64(len(value)))
		_, _ = h.Write(size[:])
		_, _ = h.Write(value)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *InstanceStore) recordMAC(name string, exists bool, raw []byte) string {
	flag := byte(0)
	if exists {
		flag = 1
	}
	return s.mac("agent-commander.instance-record.v1", []byte(name), []byte{flag}, raw)
}

func (s *InstanceStore) encodeIntent(body transactionBody) ([]byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return json.Marshal(transactionEnvelope{body, s.mac("agent-commander.instance-intent.v1", raw)})
}

func (s *InstanceStore) decodeIntent(raw []byte) (transactionBody, error) {
	var envelope transactionEnvelope
	if err := decodeCanonical(raw, &envelope); err != nil {
		return transactionBody{}, ErrTransactionRecoveryRequired
	}
	body := envelope.Body
	if body.Version != 1 || body.InstanceID != s.id || !validInstanceID(body.OperationID) || !validInstanceRecord(body.Record, body.MaxBytes) {
		return transactionBody{}, ErrTransactionRecoveryRequired
	}
	if len(body.BeforeMAC) != 64 || len(body.AfterMAC) != 64 {
		return transactionBody{}, ErrTransactionRecoveryRequired
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return transactionBody{}, ErrTransactionRecoveryRequired
	}
	if !hmac.Equal([]byte(envelope.Authentication), []byte(s.mac("agent-commander.instance-intent.v1", encoded))) {
		return transactionBody{}, ErrTransactionRecoveryRequired
	}
	return body, nil
}
