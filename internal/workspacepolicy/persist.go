package workspacepolicy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"time"
	"unicode/utf8"

	"agentcommander/internal/authorization"
)

const policyRecord = "workspace-policy-v1.json"
const policySizeLimit int64 = 4 << 20

var (
	ErrPolicyNotInitialized     = errors.New("workspace policy is not initialized")
	ErrPolicyAlreadyInitialized = errors.New("workspace policy is already initialized")
	ErrInvalidStoredPolicy      = errors.New("stored workspace policy is invalid")
)

// PolicyStore must be a protected, exclusively owned store with serialized,
// durable atomic updates and fail-closed transaction recovery. A plain
// directory or a source-controlled file is not an authoritative policy store.
// View must follow the trusted InstanceStore ViewError contract, including its
// post-callback revalidation, and a nil return must mean both the callback and
// post-callback revalidation succeeded. A fake or arbitrary implementation is
// not proof of either property.
// UpdateAtomic must return a callback error unchanged and make no write when
// the callback fails; any combined or uncertain result must not masquerade as
// one of those exact callback errors.
type PolicyStore interface {
	InstanceID() (string, error)
	ReadEntry(name string, maxBytes int64) ([]byte, bool, error)
	UpdateAtomic(name string, maxBytes int64, update func([]byte, bool) ([]byte, error)) error
	View(ctx context.Context, name string, maxBytes int64, view func([]byte, bool) error) error
}

// Persisted manages static workspace policy in a protected store. It does not
// authenticate callers or construct live run, worker, provider or approval
// evidence. Those facts must be supplied by a verified runtime integration.
// Missing or pending state is never treated as an empty policy.
type Persisted struct {
	store      PolicyStore
	instanceID string
}

type policyDocument struct {
	Version    int              `json:"version"`
	InstanceID string           `json:"instance_id"`
	Epoch      string           `json:"epoch"`
	Policy     json.RawMessage  `json:"policy"`
	Witness    *mutationWitness `json:"witness,omitempty"`
}

// PolicyVersion distinguishes revisions from different service instances or
// explicit policy initializations, even when their numeric revisions match.
type PolicyVersion struct {
	InstanceID string
	Epoch      string
	Revision   uint64
}

func NewPersisted(store PolicyStore) (*Persisted, error) {
	if store == nil {
		return nil, errors.New("protected workspace policy store is required")
	}
	value := reflect.ValueOf(store)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		if value.IsNil() {
			return nil, errors.New("protected workspace policy store is required")
		}
	}
	id, err := store.InstanceID()
	if err != nil || !validPolicyInstance(id) {
		return nil, errors.Join(authorization.ErrUnavailable, err)
	}
	return &Persisted{store: store, instanceID: id}, nil
}

func validPolicyInstance(id string) bool {
	if len(id) != 32 {
		return false
	}
	decoded, err := hex.DecodeString(id)
	return err == nil && hex.EncodeToString(decoded) == id
}

func (p *Persisted) checkInstance() error {
	if p == nil || p.store == nil {
		return authorization.ErrUnavailable
	}
	id, err := p.store.InstanceID()
	if err != nil {
		return errors.Join(authorization.ErrUnavailable, err)
	}
	if id != p.instanceID || !validPolicyInstance(id) {
		return authorization.ErrUnavailable
	}
	return nil
}

// Initialize is explicit and cannot overwrite an existing record. The caller
// must separately verify enrollment and authorize the owner performing it.
func (p *Persisted) Initialize(snapshot Snapshot) error {
	if err := p.checkInstance(); err != nil {
		return err
	}
	if snapshot.Revision != 1 {
		return ErrInvalidStoredPolicy
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	raw, err := encodePolicyDocument(p.instanceID, hex.EncodeToString(random[:]), snapshot)
	if err != nil {
		return err
	}
	return p.store.UpdateAtomic(policyRecord, policySizeLimit, func(_ []byte, exists bool) ([]byte, error) {
		if exists {
			return nil, ErrPolicyAlreadyInitialized
		}
		return raw, nil
	})
}

// Replace commits a complete policy at the next revision only if the stored
// revision still matches expected. Recovery and authorization remain the
// caller's responsibility after an uncertain write.
func (p *Persisted) Replace(expected PolicyVersion, snapshot Snapshot) error {
	if err := p.checkInstance(); err != nil {
		return err
	}
	if expected.InstanceID != p.instanceID || !validPolicyInstance(expected.Epoch) || expected.Revision == 0 || expected.Revision == ^uint64(0) || snapshot.Revision != expected.Revision+1 {
		return authorization.ErrStaleRevision
	}
	snapshot.InstanceID, snapshot.PolicyEpoch = p.instanceID, expected.Epoch
	if _, err := encodeStaticPolicy(snapshot); err != nil {
		return err
	}
	return p.store.UpdateAtomic(policyRecord, policySizeLimit, func(current []byte, exists bool) ([]byte, error) {
		if !exists {
			return nil, ErrPolicyNotInitialized
		}
		prior, epoch, err := decodePolicyDocument(current, p.instanceID)
		if err != nil {
			return nil, err
		}
		var document policyDocument
		if err := json.Unmarshal(current, &document); err != nil {
			return nil, ErrInvalidStoredPolicy
		}
		if document.Version == 2 {
			return nil, ErrMutationWitnessRequired
		}
		if epoch != expected.Epoch || prior.Revision != expected.Revision {
			return nil, authorization.ErrStaleRevision
		}
		return encodePolicyDocument(p.instanceID, epoch, snapshot)
	})
}

func (p *Persisted) read() (Snapshot, string, []byte, error) {
	if err := p.checkInstance(); err != nil {
		return Snapshot{}, "", nil, err
	}
	raw, exists, err := p.store.ReadEntry(policyRecord, policySizeLimit)
	if err != nil {
		return Snapshot{}, "", nil, errors.Join(authorization.ErrUnavailable, err)
	}
	if !exists {
		return Snapshot{}, "", nil, ErrPolicyNotInitialized
	}
	if err := p.checkInstance(); err != nil {
		return Snapshot{}, "", nil, err
	}
	snapshot, epoch, err := decodePolicyDocument(raw, p.instanceID)
	return snapshot, epoch, raw, err
}

// Load returns a fresh copy for a trusted publisher to combine with current,
// independently verified runtime evidence. It does not confer authority.
func (p *Persisted) Load() (Snapshot, error) {
	snapshot, _, _, err := p.read()
	return snapshot, err
}

// CurrentVersion returns the verified store instance, initialization epoch
// and revision. It is evidence for a later check, not a grant.
func (p *Persisted) CurrentVersion() (PolicyVersion, error) {
	snapshot, epoch, _, err := p.read()
	if err != nil {
		return PolicyVersion{}, err
	}
	return PolicyVersion{InstanceID: p.instanceID, Epoch: epoch, Revision: snapshot.Revision}, nil
}

func encodePolicyDocument(instanceID, epoch string, snapshot Snapshot) ([]byte, error) {
	if !validPolicyInstance(instanceID) || !validPolicyInstance(epoch) {
		return nil, ErrInvalidStoredPolicy
	}
	snapshot.InstanceID, snapshot.PolicyEpoch = instanceID, epoch
	policy, err := encodeStaticPolicy(snapshot)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(policyDocument{Version: 1, InstanceID: instanceID, Epoch: epoch, Policy: policy})
	if err != nil || int64(len(raw)) > policySizeLimit {
		return nil, ErrInvalidStoredPolicy
	}
	return raw, nil
}

func decodePolicyDocument(raw []byte, instanceID string) (Snapshot, string, error) {
	var document policyDocument
	if len(raw) == 0 || int64(len(raw)) > policySizeLimit || !utf8.Valid(raw) || json.Unmarshal(raw, &document) != nil || (document.Version != 1 && document.Version != 2) || document.InstanceID != instanceID || !validPolicyInstance(document.Epoch) {
		return Snapshot{}, "", ErrInvalidStoredPolicy
	}
	canonical, err := json.Marshal(document)
	if err != nil || !bytes.Equal(raw, canonical) {
		return Snapshot{}, "", ErrInvalidStoredPolicy
	}
	snapshot, err := decodeStaticPolicy(document.Policy, instanceID, document.Epoch)
	if err == nil && (document.Version == 1 && document.Witness != nil || document.Version == 2 && !validMutationWitness(document.Witness, snapshot.Revision)) {
		return Snapshot{}, "", ErrInvalidStoredPolicy
	}
	return snapshot, document.Epoch, err
}

func encodeStaticPolicy(snapshot Snapshot) ([]byte, error) {
	// Volatile execution/approval and external capability evidence must be
	// refreshed from their authoritative sources, not revived after restart.
	if len(snapshot.Runs) != 0 || len(snapshot.Workers) != 0 || len(snapshot.Hosts) != 0 || len(snapshot.ProviderCapabilities) != 0 || len(snapshot.Approvals) != 0 || !validPolicyUTF8(reflect.ValueOf(snapshot)) {
		return nil, ErrInvalidStoredPolicy
	}
	if _, err := compile(snapshot); err != nil {
		return nil, errors.Join(ErrInvalidStoredPolicy, err)
	}
	raw, err := json.Marshal(snapshot)
	if err != nil || int64(len(raw)) > policySizeLimit {
		return nil, ErrInvalidStoredPolicy
	}
	return raw, nil
}

func decodeStaticPolicy(raw []byte, instanceID, epoch string) (Snapshot, error) {
	var snapshot Snapshot
	if len(raw) == 0 || int64(len(raw)) > policySizeLimit || !utf8.Valid(raw) {
		return snapshot, ErrInvalidStoredPolicy
	}
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return Snapshot{}, ErrInvalidStoredPolicy
	}
	snapshot.InstanceID, snapshot.PolicyEpoch = instanceID, epoch
	canonical, err := encodeStaticPolicy(snapshot)
	if err != nil || !bytes.Equal(raw, canonical) {
		return Snapshot{}, ErrInvalidStoredPolicy
	}
	return snapshot, nil
}

func validPolicyUTF8(value reflect.Value) bool {
	if !value.IsValid() {
		return true
	}
	if value.Type() == reflect.TypeOf(time.Time{}) {
		return true
	}
	switch value.Kind() {
	case reflect.String:
		return utf8.ValidString(value.String())
	case reflect.Struct:
		for i := 0; i < value.NumField(); i++ {
			if !validPolicyUTF8(value.Field(i)) {
				return false
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < value.Len(); i++ {
			if !validPolicyUTF8(value.Index(i)) {
				return false
			}
		}
	case reflect.Pointer, reflect.Interface:
		if !value.IsNil() {
			return validPolicyUTF8(value.Elem())
		}
	case reflect.Map:
		iter := value.MapRange()
		for iter.Next() {
			if !validPolicyUTF8(iter.Key()) || !validPolicyUTF8(iter.Value()) {
				return false
			}
		}
	}
	return true
}
