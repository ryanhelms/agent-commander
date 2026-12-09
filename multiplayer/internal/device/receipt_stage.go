package device

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"agentcommander.network/hostkit/privatestore"
)

const receiptStageLimit = 16 << 20
const receiptStageEntryLimit = 256 << 10
const receiptStageCountLimit = 16384

var (
	ErrReceiptSourceChanged  = errors.New("legacy action receipt inventory changed during staging")
	ErrReceiptStageMissing   = errors.New("action receipts have not been staged")
	ErrReceiptStageMismatch  = errors.New("staged action receipts differ from the current source or identity")
	ErrReceiptStageInvalid   = errors.New("legacy action receipt inventory is ambiguous or exceeds staging limits")
	errReceiptsAlreadyStaged = errors.New("identical action receipts already staged")
)

type receiptStageSource interface {
	ListNested([]string, int) ([]string, bool, error)
	ReadNestedEntry([]string, string, int64) ([]byte, bool, error)
}

type stagedReceipt struct {
	name string
	raw  []byte
}
type receiptStageSnapshot struct {
	exists    bool
	inventory []string
	receipts  []stagedReceipt
}

func readReceiptStageSnapshot(ctx context.Context, source receiptStageSource, components []string) (receiptStageSnapshot, error) {
	if ctx == nil || source == nil {
		return receiptStageSnapshot{}, ErrReceiptStageInvalid
	}
	if err := ctx.Err(); err != nil {
		return receiptStageSnapshot{}, err
	}
	names, exists, err := source.ListNested(components, receiptStageCountLimit)
	if err != nil {
		return receiptStageSnapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return receiptStageSnapshot{}, err
	}
	if len(names) > receiptStageCountLimit || !exists && len(names) != 0 {
		return receiptStageSnapshot{}, ErrReceiptStageInvalid
	}
	names = append([]string(nil), names...)
	sort.Strings(names)
	snapshot := receiptStageSnapshot{exists: exists, inventory: names}
	seen := make(map[string]bool)
	total := 0
	for i, name := range names {
		if err := ctx.Err(); err != nil {
			return receiptStageSnapshot{}, err
		}
		if name == "" || len(name) > 255 || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) || i > 0 && name == names[i-1] {
			return receiptStageSnapshot{}, ErrReceiptStageInvalid
		}
		if !strings.EqualFold(filepath.Ext(name), ".json") {
			continue
		}
		// Receipt names are ASCII on the legacy writer. Reject other names
		// rather than silently collapse platform-dependent Unicode aliases.
		for _, c := range name {
			if c > 127 {
				return receiptStageSnapshot{}, ErrReceiptStageInvalid
			}
		}
		folded := strings.ToLower(name)
		if seen[folded] {
			return receiptStageSnapshot{}, ErrReceiptStageInvalid
		}
		seen[folded] = true
		raw, present, err := source.ReadNestedEntry(components, name, receiptStageEntryLimit)
		if err != nil {
			return receiptStageSnapshot{}, err
		}
		if err := ctx.Err(); err != nil {
			return receiptStageSnapshot{}, err
		}
		if !present {
			return receiptStageSnapshot{}, ErrReceiptSourceChanged
		}
		if len(raw) > receiptStageEntryLimit || len(name) > receiptStageLimit-total-8 || len(raw) > receiptStageLimit-total-8-len(name) {
			return receiptStageSnapshot{}, ErrReceiptStageInvalid
		}
		total += 8 + len(name) + len(raw)
		snapshot.receipts = append(snapshot.receipts, stagedReceipt{name: name, raw: bytes.Clone(raw)})
	}
	return snapshot, nil
}

func sameReceiptSnapshot(a, b receiptStageSnapshot) bool {
	if a.exists != b.exists || len(a.inventory) != len(b.inventory) || len(a.receipts) != len(b.receipts) {
		return false
	}
	for i := range a.inventory {
		if a.inventory[i] != b.inventory[i] {
			return false
		}
	}
	for i := range a.receipts {
		if a.receipts[i].name != b.receipts[i].name || !bytes.Equal(a.receipts[i].raw, b.receipts[i].raw) {
			return false
		}
	}
	return true
}

func receiptStageRecord(binding policyStageBinding, snapshot receiptStageSnapshot) (string, []byte, error) {
	if !validPolicyStageBinding(binding) || !snapshot.exists && (len(snapshot.inventory) != 0 || len(snapshot.receipts) != 0) {
		return "", nil, ErrReceiptStageInvalid
	}
	header, err := json.Marshal(binding)
	if err != nil || len(header) > receiptStageLimit-13 {
		return "", nil, ErrReceiptStageInvalid
	}
	total := 13 + len(header)
	for _, receipt := range snapshot.receipts {
		if len(receipt.name) > 255 || len(receipt.raw) > receiptStageEntryLimit || len(receipt.name) > receiptStageLimit-total-8 || len(receipt.raw) > receiptStageLimit-total-8-len(receipt.name) {
			return "", nil, ErrReceiptStageInvalid
		}
		total += 8 + len(receipt.name) + len(receipt.raw)
	}
	raw := make([]byte, total)
	binary.BigEndian.PutUint32(raw, uint32(len(header)))
	copy(raw[4:], header)
	offset := 4 + len(header)
	copy(raw[offset:], "ACR1")
	offset += 4
	if snapshot.exists {
		raw[offset] = 1
	}
	offset++
	binary.BigEndian.PutUint32(raw[offset:], uint32(len(snapshot.receipts)))
	offset += 4
	for _, receipt := range snapshot.receipts {
		binary.BigEndian.PutUint32(raw[offset:], uint32(len(receipt.name)))
		offset += 4
		binary.BigEndian.PutUint32(raw[offset:], uint32(len(receipt.raw)))
		offset += 4
		copy(raw[offset:], receipt.name)
		offset += len(receipt.name)
		copy(raw[offset:], receipt.raw)
		offset += len(receipt.raw)
	}
	return "device-receipts-v1-" + key(string(header)) + ".json", raw, nil
}

func stageReceiptCopy(ctx context.Context, target policyStageStore, source receiptStageSource, components []string, binding policyStageBinding) error {
	before, err := readReceiptStageSnapshot(ctx, source, components)
	if err != nil {
		return err
	}
	name, staged, err := receiptStageRecord(binding, before)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err = target.UpdateAtomic(name, receiptStageLimit, func(current []byte, exists bool) ([]byte, error) {
		if exists {
			if bytes.Equal(current, staged) {
				return nil, errReceiptsAlreadyStaged
			}
			return nil, ErrReceiptStageMismatch
		}
		return staged, nil
	})
	if err != nil && !errors.Is(err, errReceiptsAlreadyStaged) {
		return err
	}
	after, err := readReceiptStageSnapshot(ctx, source, components)
	if err != nil {
		return err
	}
	if !sameReceiptSnapshot(before, after) {
		return ErrReceiptSourceChanged
	}
	return nil
}

func inspectReceiptCopy(ctx context.Context, target policyStageStore, source receiptStageSource, components []string, binding policyStageBinding) error {
	before, err := readReceiptStageSnapshot(ctx, source, components)
	if err != nil {
		return err
	}
	name, staged, err := receiptStageRecord(binding, before)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	actual, exists, err := target.ReadEntry(name, receiptStageLimit)
	if err != nil {
		return err
	}
	if !exists {
		return ErrReceiptStageMissing
	}
	if !bytes.Equal(actual, staged) {
		return ErrReceiptStageMismatch
	}
	after, err := readReceiptStageSnapshot(ctx, source, components)
	if err != nil {
		return err
	}
	if !sameReceiptSnapshot(before, after) {
		return ErrReceiptSourceChanged
	}
	return nil
}

func receiptStageComponents(selection policyStageSelection) []string {
	return []string{key(selection.session.User), "device-action-receipts"}
}

// StageCurrentActionReceipts copies the current cached session's legacy
// receipts into the protected store. This is non-authoritative: it neither
// fences legacy writers nor changes live quota, replay or admission behavior.
func (a *Agent) StageCurrentActionReceipts(ctx context.Context, target *privatestore.InstanceStore) error {
	selection, err := a.selectPolicyStage(ctx)
	if err != nil {
		return err
	}
	if target == nil {
		return ErrReceiptStageInvalid
	}
	instanceID, err := target.InstanceID()
	if err != nil {
		return err
	}
	source, err := openPolicyStageSource(target, selection, nil)
	if err != nil {
		return err
	}
	defer source.Close()
	if err := a.recheckPolicyStage(ctx, selection); err != nil {
		return err
	}
	if err := stageReceiptCopy(ctx, target, source, receiptStageComponents(selection), selection.binding(instanceID)); err != nil {
		return err
	}
	if err := target.CheckLegacyDirectory(source); err != nil {
		return err
	}
	return a.recheckPolicyStage(ctx, selection)
}

// InspectCurrentActionReceipts compares the staged bytes and current source;
// it does not authorize the staged copy or establish a consistent snapshot.
func (a *Agent) InspectCurrentActionReceipts(ctx context.Context, target *privatestore.InstanceStore) error {
	selection, err := a.selectPolicyStage(ctx)
	if err != nil {
		return err
	}
	if target == nil {
		return ErrReceiptStageInvalid
	}
	instanceID, err := target.InstanceID()
	if err != nil {
		return err
	}
	source, err := openPolicyStageSource(target, selection, nil)
	if err != nil {
		return err
	}
	defer source.Close()
	if err := inspectReceiptCopy(ctx, target, source, receiptStageComponents(selection), selection.binding(instanceID)); err != nil {
		return err
	}
	if err := target.CheckLegacyDirectory(source); err != nil {
		return err
	}
	return a.recheckPolicyStage(ctx, selection)
}

// RecoverCurrentActionReceiptStage requires the exact authenticated pending
// operation and unchanged current source. It never makes the stage authoritative.
func (a *Agent) RecoverCurrentActionReceiptStage(ctx context.Context, target *privatestore.InstanceStore, expected privatestore.PendingTransaction) error {
	selection, err := a.selectPolicyStage(ctx)
	if err != nil {
		return err
	}
	if target == nil || expected.InstanceID == "" {
		return privatestore.ErrTransactionIdentityMismatch
	}
	source, err := openPolicyStageSource(target, selection, &expected)
	if err != nil {
		return err
	}
	defer source.Close()
	components := receiptStageComponents(selection)
	before, err := readReceiptStageSnapshot(ctx, source, components)
	if err != nil {
		return err
	}
	binding := selection.binding(expected.InstanceID)
	name, replacement, err := receiptStageRecord(binding, before)
	if err != nil {
		return err
	}
	if name != expected.Record {
		return privatestore.ErrTransactionIdentityMismatch
	}
	if err := target.CheckLegacyDirectoryForRecovery(source, expected); err != nil {
		return err
	}
	if err := a.recheckPolicyStage(ctx, selection); err != nil {
		return err
	}
	if err := target.RecoverWithReplacement(expected, replacement); err != nil {
		return err
	}
	if err := target.CheckLegacyDirectory(source); err != nil {
		return err
	}
	after, err := readReceiptStageSnapshot(ctx, source, components)
	if err != nil {
		return err
	}
	if !sameReceiptSnapshot(before, after) {
		return ErrReceiptSourceChanged
	}
	if err := inspectReceiptCopy(ctx, target, source, components, binding); err != nil {
		return err
	}
	return a.recheckPolicyStage(ctx, selection)
}
