package workspacepolicy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"agentcommander/internal/authorization"
)

var (
	ErrMutationWitnessRequired    = errors.New("policy mutations require the witnessed coordinator")
	ErrMutationWitnessInitialized = errors.New("policy mutation witness is already initialized")
	ErrMutationConflict           = errors.New("policy mutation operation ID conflicts with its original request")
	ErrMutationWitnessFull        = errors.New("policy mutation witness is full")
	ErrReconciliationRequired     = errors.New("policy admission requires trusted reconciliation")
	ErrMutationCoordinatorActive  = errors.New("policy mutation coordinator is already active")
	ErrMutationCoordinatorClosed  = errors.New("policy mutation coordinator is closed")
)

const mutationWitnessLimit = 512

var activeMutationCoordinators = struct {
	sync.Mutex
	byInstance map[string]*MutationCoordinator
}{byInstance: make(map[string]*MutationCoordinator)}

type mutationWitness struct {
	Version  int                      `json:"version"`
	KeyID    string                   `json:"key_id"`
	Receipts []mutationWitnessReceipt `json:"receipts"`
}

type mutationWitnessReceipt struct {
	OperationID string `json:"operation_id"`
	RequestTag  string `json:"request_tag"`
	Revision    uint64 `json:"revision"`
}

// MutationBinding contains server-resolved identity and a digest of the exact
// canonical replacement. It does not authenticate a caller or establish that
// the replacement is limited to Target; the trusted service must verify both.
type MutationBinding struct {
	InstanceID        string
	PolicyEpoch       string
	ExpectedRevision  uint64
	OperationID       string
	Operation         authorization.Operation
	Actor             authorization.Principal
	Target            authorization.Target
	ReplacementSHA256 [32]byte
}

// MutationBinder must use a stable, privately managed keyed authentication
// algorithm over every binding field, with fixed ordering and domain
// separation. KeyID identifies the same immutable key across restarts. The
// caller owns authenticated identity construction and key lifecycle; this
// package has no default binder and does not persist a key or raw arguments.
type MutationBinder interface {
	KeyID() string
	Bind(context.Context, MutationBinding) ([32]byte, error)
}

type MutationRequest struct {
	OperationID string
	Actor       authorization.Principal
	Target      authorization.Target
	Expected    PolicyVersion
	Replacement Snapshot
}

type MutationReceipt struct {
	OperationID string
	Version     PolicyVersion
}

type ReconciliationState struct {
	Version  PolicyVersion
	Receipts []MutationReceipt
}

// ReconciliationSource is a trusted external owner of outstanding request
// evidence. Confirm must establish that all relevant requests for this state
// have been reconciled and that later submissions use this coordinator. It
// executes under the coordinator gate, so it must be bounded, perform no
// network I/O, and must not re-enter the coordinator or policy store. An
// empty local journal or a synthetic test source does not establish this fact.
type ReconciliationSource interface {
	Confirm(context.Context, ReconciliationState) error
}

// MutationCoordinator serializes witnessed replacements and point-in-time
// policy evaluations that use this same coordinator. A new coordinator starts
// blocked, including after a clean restart; it requires a trusted external
// reconciliation source before evaluating admissions. Callers must provide
// one service-owned coordinator and prevent other writers from bypassing it.
// Construction enforces one live coordinator per instance ID in this process;
// cross-process exclusion depends on the store's own lifetime lock. The real
// InstanceStore supplies that lock, but arbitrary PolicyStore implementations
// and raw store writers may not enforce this boundary.
// It does not authenticate callers, provide a durable external witness, fence
// external actions or isolate workers. No production caller is wired here.
type MutationCoordinator struct {
	mu            sync.Mutex
	policy        *Persisted
	binder        MutationBinder
	keyID         string
	ready         bool
	readyEpoch    string
	readyRevision uint64
	closed        bool
}

func NewMutationCoordinator(policy *Persisted, binder MutationBinder) (*MutationCoordinator, error) {
	if policy == nil || policy.store == nil || isNilMutationDependency(binder) {
		return nil, authorization.ErrUnavailable
	}
	keyID := binder.KeyID()
	if !validMutationIdentifier(keyID, 128) {
		return nil, authorization.ErrInvalidRequest
	}
	if err := policy.checkInstance(); err != nil {
		return nil, err
	}
	activeMutationCoordinators.Lock()
	defer activeMutationCoordinators.Unlock()
	if activeMutationCoordinators.byInstance[policy.instanceID] != nil {
		return nil, ErrMutationCoordinatorActive
	}
	c := &MutationCoordinator{policy: policy, binder: binder, keyID: keyID}
	activeMutationCoordinators.byInstance[policy.instanceID] = c
	return c, nil
}

// Close waits for active evaluations and mutations, revokes this handle, and
// permits a new coordinator to be constructed in its initially blocked state.
// The caller closes the underlying store only after closing the coordinator.
func (c *MutationCoordinator) Close() error {
	if c == nil {
		return ErrMutationCoordinatorClosed
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.activeLocked() {
		return ErrMutationCoordinatorClosed
	}
	c.ready, c.closed = false, true
	activeMutationCoordinators.Lock()
	defer activeMutationCoordinators.Unlock()
	if activeMutationCoordinators.byInstance[c.policy.instanceID] != c {
		return ErrMutationCoordinatorClosed
	}
	delete(activeMutationCoordinators.byInstance, c.policy.instanceID)
	return nil
}

// activeLocked requires c.mu. Checking object identity also prevents a copied
// coordinator value from creating an independent gate for the same instance.
func (c *MutationCoordinator) activeLocked() bool {
	if c.closed || c.policy == nil {
		return false
	}
	activeMutationCoordinators.Lock()
	defer activeMutationCoordinators.Unlock()
	return activeMutationCoordinators.byInstance[c.policy.instanceID] == c
}

func isNilMutationDependency(value any) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	}
	return false
}

func validMutationIdentifier(value string, limit int) bool {
	if value == "" || len(value) > limit {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

func validMutationActor(actor authorization.Principal) bool {
	valid := func(value string, limit int) bool {
		return value != "" && len(value) <= limit && utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
	}
	return valid(actor.Kind, 64) && valid(actor.ID, 256)
}

func validMutationTarget(target authorization.Target) bool {
	valid := func(value string) bool {
		return len(value) <= 256 && utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
	}
	return valid(target.WorkspaceID) && valid(target.ProjectID) && valid(target.AttachmentID) &&
		(target.WorkspaceID != "" || target.ProjectID == "" && target.AttachmentID == "") &&
		(target.ProjectID != "" || target.AttachmentID == "")
}

func validMutationWitness(w *mutationWitness, revision uint64) bool {
	if w == nil || w.Version != 1 || !validMutationIdentifier(w.KeyID, 128) || w.Receipts == nil || len(w.Receipts) > mutationWitnessLimit {
		return false
	}
	seen := make(map[string]bool, len(w.Receipts))
	var prior uint64
	for _, receipt := range w.Receipts {
		if !validMutationIdentifier(receipt.OperationID, 128) || seen[receipt.OperationID] || receipt.Revision == 0 || receipt.Revision <= prior || receipt.Revision > revision || len(receipt.RequestTag) != 64 || receipt.RequestTag != strings.ToLower(receipt.RequestTag) {
			return false
		}
		if _, err := hex.DecodeString(receipt.RequestTag); err != nil {
			return false
		}
		seen[receipt.OperationID], prior = true, receipt.Revision
	}
	return len(w.Receipts) == 0 || prior == revision
}

func decodeWitnessedDocument(raw []byte, instance string) (policyDocument, Snapshot, error) {
	snapshot, _, err := decodePolicyDocument(raw, instance)
	if err != nil {
		return policyDocument{}, Snapshot{}, err
	}
	var doc policyDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return policyDocument{}, Snapshot{}, ErrInvalidStoredPolicy
	}
	if doc.Version != 2 || doc.Witness == nil {
		return policyDocument{}, Snapshot{}, ErrMutationWitnessRequired
	}
	return doc, snapshot, nil
}

// EnableWitness explicitly upgrades one V1 record without changing its policy,
// revision or epoch. It does not migrate legacy state or open admissions. A
// canceled return after persistence may mean the upgrade already succeeded;
// the caller must inspect and reconcile, not assume the V1 record remains.
func (c *MutationCoordinator) EnableWitness(ctx context.Context, expected PolicyVersion) error {
	if c == nil || ctx == nil {
		return authorization.ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.activeLocked() {
		return ErrMutationCoordinatorClosed
	}
	c.ready = false
	if err := c.policy.checkInstance(); err != nil {
		return err
	}
	err := c.policy.store.UpdateAtomic(policyRecord, policySizeLimit, func(raw []byte, exists bool) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrPolicyNotInitialized
		}
		current, epoch, err := decodePolicyDocument(raw, c.policy.instanceID)
		if err != nil {
			return nil, err
		}
		var doc policyDocument
		if err := json.Unmarshal(raw, &doc); err != nil {
			return nil, ErrInvalidStoredPolicy
		}
		if doc.Version == 2 {
			return nil, ErrMutationWitnessInitialized
		}
		if expected.InstanceID != c.policy.instanceID || expected.Epoch != epoch || expected.Revision != current.Revision {
			return nil, authorization.ErrStaleRevision
		}
		doc.Version = 2
		doc.Witness = &mutationWitness{Version: 1, KeyID: c.keyID, Receipts: []mutationWitnessReceipt{}}
		next, err := json.Marshal(doc)
		if err != nil || int64(len(next)) > policySizeLimit {
			return nil, ErrInvalidStoredPolicy
		}
		return next, nil
	})
	if err != nil {
		return err
	}
	return ctx.Err()
}

// Apply atomically records an exact operation and the replacement policy.
// It may be used to replay an authorized mutation while admission is blocked.
// The caller must authenticate and authorize the actor before invoking it.
// A duplicate operation returns its original receipt only when every bound
// field matches; a full witness never discards old receipts automatically.
func (c *MutationCoordinator) Apply(ctx context.Context, request MutationRequest) (MutationReceipt, error) {
	if c == nil || ctx == nil {
		return MutationReceipt{}, authorization.ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return MutationReceipt{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.activeLocked() {
		return MutationReceipt{}, ErrMutationCoordinatorClosed
	}
	wasReady := c.ready
	if !validMutationIdentifier(request.OperationID, 128) || !validMutationActor(request.Actor) || !validMutationTarget(request.Target) || request.Expected.InstanceID != c.policy.instanceID || !validPolicyInstance(request.Expected.Epoch) || request.Expected.Revision == 0 || request.Expected.Revision == ^uint64(0) || request.Replacement.Revision != request.Expected.Revision+1 {
		return MutationReceipt{}, authorization.ErrInvalidRequest
	}
	request.Replacement.InstanceID, request.Replacement.PolicyEpoch = request.Expected.InstanceID, request.Expected.Epoch
	policyRaw, err := encodeStaticPolicy(request.Replacement)
	if err != nil {
		return MutationReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return MutationReceipt{}, err
	}
	c.ready = false
	binding := MutationBinding{InstanceID: request.Expected.InstanceID, PolicyEpoch: request.Expected.Epoch, ExpectedRevision: request.Expected.Revision, OperationID: request.OperationID, Operation: authorization.Operation{ID: "workspace.policy.replace", Version: 1, Action: "write"}, Actor: request.Actor, Target: request.Target, ReplacementSHA256: sha256.Sum256(policyRaw)}
	tag, err := c.binder.Bind(ctx, binding)
	if err != nil {
		return MutationReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		c.ready = wasReady
		return MutationReceipt{}, err
	}
	if err := c.policy.checkInstance(); err != nil {
		c.ready = false
		return MutationReceipt{}, err
	}
	var receipt MutationReceipt
	replayed := errors.New("policy mutation already applied")
	err = c.policy.store.UpdateAtomic(policyRecord, policySizeLimit, func(current []byte, exists bool) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrPolicyNotInitialized
		}
		doc, prior, err := decodeWitnessedDocument(current, c.policy.instanceID)
		if err != nil {
			return nil, err
		}
		if doc.Witness.KeyID != c.keyID {
			return nil, authorization.ErrUnavailable
		}
		if wasReady && (doc.Epoch != c.readyEpoch || prior.Revision != c.readyRevision) {
			return nil, authorization.ErrUnavailable
		}
		for _, existing := range doc.Witness.Receipts {
			if existing.OperationID != request.OperationID {
				continue
			}
			stored, err := hex.DecodeString(existing.RequestTag)
			if err != nil || subtle.ConstantTimeCompare(stored, tag[:]) != 1 {
				return nil, ErrMutationConflict
			}
			receipt = MutationReceipt{OperationID: existing.OperationID, Version: PolicyVersion{InstanceID: doc.InstanceID, Epoch: doc.Epoch, Revision: existing.Revision}}
			return nil, replayed
		}
		if doc.Epoch != request.Expected.Epoch || prior.Revision != request.Expected.Revision {
			return nil, authorization.ErrStaleRevision
		}
		if len(doc.Witness.Receipts) >= mutationWitnessLimit {
			return nil, ErrMutationWitnessFull
		}
		doc.Policy = json.RawMessage(bytes.Clone(policyRaw))
		doc.Witness.Receipts = append(doc.Witness.Receipts, mutationWitnessReceipt{OperationID: request.OperationID, RequestTag: hex.EncodeToString(tag[:]), Revision: request.Replacement.Revision})
		next, err := json.Marshal(doc)
		if err != nil || int64(len(next)) > policySizeLimit {
			return nil, ErrInvalidStoredPolicy
		}
		receipt = MutationReceipt{OperationID: request.OperationID, Version: PolicyVersion{InstanceID: doc.InstanceID, Epoch: doc.Epoch, Revision: request.Replacement.Revision}}
		return next, nil
	})
	if err == replayed {
		c.ready = wasReady
		if err := ctx.Err(); err != nil {
			return MutationReceipt{}, err
		}
		return receipt, nil
	}
	if err != nil {
		// InstanceStore returns callback errors unchanged and makes no write
		// in that case. Do not use errors.Is here: a combined uncertainty
		// must not be mistaken for a no-write result.
		if err == authorization.ErrStaleRevision || err == ErrMutationConflict || err == ErrMutationWitnessFull || err == context.Canceled || err == context.DeadlineExceeded {
			c.ready = wasReady
		}
		return MutationReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		c.ready = false
		return MutationReceipt{}, err
	}
	if wasReady {
		c.readyRevision = request.Replacement.Revision
	}
	c.ready = wasReady
	return receipt, nil
}

// Reconcile delegates outstanding-request completeness to a trusted source.
// It holds the coordinator gate and rechecks the protected record afterward.
// No implementation is installed by this package or by service startup.
func (c *MutationCoordinator) Reconcile(ctx context.Context, source ReconciliationSource) error {
	if c == nil {
		return ErrReconciliationRequired
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.activeLocked() {
		return ErrMutationCoordinatorClosed
	}
	c.ready = false
	if ctx == nil || isNilMutationDependency(source) {
		return ErrReconciliationRequired
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	snapshot, epoch, raw, err := c.policy.read()
	if err != nil {
		return err
	}
	doc, _, err := decodeWitnessedDocument(raw, c.policy.instanceID)
	if err != nil {
		return err
	}
	if doc.Witness.KeyID != c.keyID {
		return authorization.ErrUnavailable
	}
	state := ReconciliationState{Version: PolicyVersion{InstanceID: c.policy.instanceID, Epoch: epoch, Revision: snapshot.Revision}}
	for _, receipt := range doc.Witness.Receipts {
		state.Receipts = append(state.Receipts, MutationReceipt{OperationID: receipt.OperationID, Version: PolicyVersion{InstanceID: c.policy.instanceID, Epoch: epoch, Revision: receipt.Revision}})
	}
	if err := source.Confirm(ctx, state); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, _, after, err := c.policy.read()
	if err != nil {
		return err
	}
	if !bytes.Equal(raw, after) {
		return authorization.ErrStaleRevision
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.readyEpoch, c.readyRevision, c.ready = epoch, snapshot.Revision, true
	return nil
}

// Evaluate serializes a point-in-time decision with mutations through this
// coordinator. It does not reserve authority once it returns, and cannot
// fence external actions or result delivery.
func (c *MutationCoordinator) Evaluate(ctx context.Context, runtime *Runtime, request authorization.Request) (authorization.Decision, error) {
	denied := authorization.Decision{Outcome: authorization.Deny}
	if c == nil || ctx == nil || runtime == nil || runtime.policy != c.policy {
		return denied, authorization.ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return denied, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	completed := false
	defer func() {
		if !completed {
			c.ready = false
		}
	}()
	decision, err := c.evaluateLocked(ctx, runtime, request)
	completed = true
	return decision, err
}

func (c *MutationCoordinator) evaluateLocked(ctx context.Context, runtime *Runtime, request authorization.Request) (authorization.Decision, error) {
	denied := authorization.Decision{Outcome: authorization.Deny}
	if !c.activeLocked() {
		return denied, ErrMutationCoordinatorClosed
	}
	if !c.ready {
		return denied, ErrReconciliationRequired
	}
	// Validate only request syntax here; the real evaluator still checks all
	// policy and evidence. This pure rejection cannot change protected state.
	_, err := authorization.Evaluate(ctx, evaluatorFunc(func(_ context.Context, request authorization.Request) (authorization.Decision, error) {
		return authorization.Decision{Outcome: authorization.Deny, Revision: request.ExpectedRevision}, nil
	}), request)
	if err != nil {
		return denied, err
	}
	if request.InstanceID != c.policy.instanceID {
		return denied, authorization.ErrInvalidRequest
	}
	if request.PolicyEpoch != c.readyEpoch {
		return denied, authorization.ErrInvalidRequest
	}
	if request.ExpectedRevision != "" {
		version, err := c.policy.CurrentVersion()
		if err != nil {
			c.ready = false
			return denied, err
		}
		if version.Epoch != c.readyEpoch || version.Revision != c.readyRevision {
			c.ready = false
			return denied, authorization.ErrStaleRevision
		}
		if request.PolicyEpoch != version.Epoch {
			return denied, authorization.ErrInvalidRequest
		}
		if request.ExpectedRevision != strconv.FormatUint(version.Revision, 10) {
			return denied, authorization.ErrStaleRevision
		}
	}
	version := PolicyVersion{InstanceID: c.policy.instanceID, Epoch: c.readyEpoch, Revision: c.readyRevision}
	decision, err := runtime.evaluate(ctx, request, &version)
	if err != nil {
		failure, ok := err.(*runtimeViewFailure)
		if !ok || failure == nil || !failure.cancellationOnly {
			c.ready = false
		}
		return denied, err
	}
	return decision, nil
}
