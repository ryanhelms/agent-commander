package device

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"agentcommander.network/hostkit/argumentdigest"
	"agentcommander.network/hostkit/privatestore"
	"agentcommander.network/pilot/internal/devicekeys"
	"agentcommander.network/pilot/internal/identity"
)

// A protected instance record has a 16 MiB limit, including this binding and
// framing. Each policy object member must separately fit the shared 64 KiB
// validation profile. Staging never changes the legacy parser or live policy.
const policyStageLimit = 16 << 20

var (
	ErrPolicySourceMissing = errors.New("legacy device policy is missing")
	ErrPolicySourceChanged = errors.New("legacy device policy or session changed during staging")
	ErrPolicyStageMissing  = errors.New("device policy has not been staged")
	ErrPolicyStageMismatch = errors.New("staged device policy differs from the current source or identity")
	ErrPolicyStageIdentity = errors.New("device policy staging identity is unavailable or changed")
)

var errPolicyAlreadyStaged = errors.New("identical device policy is already staged")

type policyStageBinding struct {
	Version    int    `json:"version"`
	InstanceID string `json:"instance_id"`
	Relay      string `json:"relay"`
	ServerID   string `json:"server_id"`
	Pin        string `json:"pin"`
	User       string `json:"user"`
	Device     string `json:"device"`
}

func validPolicyStageBinding(binding policyStageBinding) bool {
	validField := func(value string, max int, required bool) bool {
		return (!required || value != "") && len(value) <= max && utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
	}
	return binding.Version == 1 && validField(binding.InstanceID, 128, true) && validField(binding.Relay, 2048, true) &&
		validField(binding.ServerID, 128, false) && validField(binding.Pin, 512, false) &&
		validField(binding.User, 256, true) && validField(binding.Device, 256, true)
}

type policyStageSelection struct {
	session    identity.Session
	keys       *devicekeys.Keys
	relay      string
	server     string
	pin        string
	dir        string
	name       string
	checkpoint string
}

// selectPolicyStage uses the cached device session only; it does not make an
// online relay authorization decision or establish a new session.
func (a *Agent) selectPolicyStage(ctx context.Context) (policyStageSelection, error) {
	if ctx == nil {
		return policyStageSelection{}, ErrPolicyStageIdentity
	}
	if err := ctx.Err(); err != nil {
		return policyStageSelection{}, err
	}
	if a == nil {
		return policyStageSelection{}, ErrPolicyStageIdentity
	}
	a.mu.Lock()
	s := policyStageSelection{session: a.creds.Session, keys: a.keys, relay: a.cfg.Relay, server: a.cfg.ServerID, pin: a.cfg.Pin, dir: a.cfg.Dir}
	valid := s.keys != nil && a.creds.Keys == s.keys && s.relay != "" && a.identity.BaseURL == s.relay && a.cfg.Roots == nil &&
		s.session.User != "" && s.session.Device != "" && s.session.AccessToken != "" && s.session.ExpiresAt.After(a.clock().Wall()) &&
		len(s.dir) <= 4096 && utf8.ValidString(s.dir) && !strings.ContainsFunc(s.dir, unicode.IsControl) &&
		filepath.IsAbs(s.dir) && filepath.Clean(s.dir) == s.dir && validPolicyStageBinding(s.binding("selection"))
	if valid {
		s.name = filepath.Base(a.policyPath(s.session.User))
		s.checkpoint = filepath.Base(a.chatCheckpointPath(s.session))
		valid = s.name != s.checkpoint
	}
	a.mu.Unlock()
	if !valid {
		return policyStageSelection{}, ErrPolicyStageIdentity
	}
	pub, err := s.keys.Public()
	if err != nil || pub.Device != s.session.Device {
		return policyStageSelection{}, ErrPolicyStageIdentity
	}
	return s, nil
}

func (a *Agent) recheckPolicyStage(ctx context.Context, before policyStageSelection) error {
	if ctx == nil {
		return ErrPolicyStageIdentity
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	unchanged := a.creds.Session == before.session && a.keys == before.keys && a.creds.Keys == before.keys &&
		a.cfg.Relay == before.relay && a.identity.BaseURL == before.relay && a.cfg.ServerID == before.server &&
		a.cfg.Pin == before.pin && a.cfg.Roots == nil && a.cfg.Dir == before.dir &&
		a.creds.Session.ExpiresAt.After(a.clock().Wall()) && filepath.Base(a.policyPath(before.session.User)) == before.name &&
		filepath.Base(a.chatCheckpointPath(before.session)) == before.checkpoint
	a.mu.Unlock()
	if !unchanged {
		return ErrPolicySourceChanged
	}
	return nil
}

func (s policyStageSelection) binding(instanceID string) policyStageBinding {
	return policyStageBinding{Version: 1, InstanceID: instanceID, Relay: s.relay, ServerID: s.server, Pin: s.pin, User: s.session.User, Device: s.session.Device}
}

func openPolicyStageSource(target *privatestore.InstanceStore, s policyStageSelection, pending *privatestore.PendingTransaction) (*privatestore.LegacyDirectory, error) {
	if target == nil {
		return nil, ErrPolicyStageIdentity
	}
	var err error
	if pending == nil {
		err = target.CheckStateDirectory(s.dir)
	} else {
		err = target.CheckStateDirectoryForRecovery(s.dir, *pending)
	}
	if err != nil {
		return nil, err
	}
	source, err := privatestore.OpenLegacyDirectory(s.dir)
	if err != nil {
		return nil, err
	}
	if pending == nil {
		err = target.CheckLegacyDirectory(source)
	} else {
		err = target.CheckLegacyDirectoryForRecovery(source, *pending)
	}
	if err != nil {
		_ = source.Close()
		return nil, err
	}
	return source, nil
}

type policyStageSource interface {
	ReadEntry(string, int64) ([]byte, bool, error)
}

type policyStageStore interface {
	ReadEntry(string, int64) ([]byte, bool, error)
	UpdateAtomic(string, int64, func([]byte, bool) ([]byte, error)) error
}

func readPolicyStageSource(source policyStageSource, name string) ([]byte, error) {
	raw, exists, err := source.ReadEntry(name, policyStageLimit)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrPolicySourceMissing
	}
	return raw, nil
}

type policyStageCheckpoint struct {
	raw    []byte
	exists bool
}
type policyStageSnapshot struct {
	policy     []byte
	checkpoint policyStageCheckpoint
}

func readPolicyStageSnapshot(source policyStageSource, policyName, checkpointName string) (policyStageSnapshot, error) {
	policy, err := readPolicyStageSource(source, policyName)
	if err != nil {
		return policyStageSnapshot{}, err
	}
	if checkpointName == "" || checkpointName == policyName {
		return policyStageSnapshot{}, ErrPolicyStageIdentity
	}
	raw, exists, err := source.ReadEntry(checkpointName, policyStageLimit)
	if err != nil {
		return policyStageSnapshot{}, err
	}
	return policyStageSnapshot{policy: policy, checkpoint: policyStageCheckpoint{raw: raw, exists: exists}}, nil
}
func samePolicyStageSnapshot(a, b policyStageSnapshot) bool {
	return bytes.Equal(a.policy, b.policy) && a.checkpoint.exists == b.checkpoint.exists && bytes.Equal(a.checkpoint.raw, b.checkpoint.raw)
}
func stagePolicyCopy(target policyStageStore, source policyStageSource, sourceName, checkpointName string, binding policyStageBinding) error {
	before, err := readPolicyStageSnapshot(source, sourceName, checkpointName)
	if err != nil {
		return err
	}
	name, staged, err := policyStageRecord(binding, before.policy, before.checkpoint)
	if err != nil {
		return err
	}
	if name == sourceName || name == checkpointName {
		return ErrPolicyStageIdentity
	}
	err = target.UpdateAtomic(name, policyStageLimit, func(current []byte, exists bool) ([]byte, error) {
		if exists {
			if bytes.Equal(current, staged) {
				return nil, errPolicyAlreadyStaged
			}
			return nil, ErrPolicyStageMismatch
		}
		return staged, nil
	})
	if err != nil && !errors.Is(err, errPolicyAlreadyStaged) {
		return err
	}
	after, err := readPolicyStageSnapshot(source, sourceName, checkpointName)
	if err != nil {
		return err
	}
	if !samePolicyStageSnapshot(before, after) {
		return ErrPolicySourceChanged
	}
	return nil
}
func inspectPolicyCopy(target policyStageStore, source policyStageSource, sourceName, checkpointName string, binding policyStageBinding) error {
	before, err := readPolicyStageSnapshot(source, sourceName, checkpointName)
	if err != nil {
		return err
	}
	name, expected, err := policyStageRecord(binding, before.policy, before.checkpoint)
	if err != nil {
		return err
	}
	if name == sourceName || name == checkpointName {
		return ErrPolicyStageIdentity
	}
	actual, exists, err := target.ReadEntry(name, policyStageLimit)
	if err != nil {
		return err
	}
	if !exists {
		return ErrPolicyStageMissing
	}
	if !bytes.Equal(actual, expected) {
		return ErrPolicyStageMismatch
	}
	after, err := readPolicyStageSnapshot(source, sourceName, checkpointName)
	if err != nil {
		return err
	}
	if !samePolicyStageSnapshot(before, after) {
		return ErrPolicySourceChanged
	}
	return nil
}

// StageCurrentPolicy copies the signed-in device's legacy policy into its
// separately enrolled protected instance store. It neither changes the legacy
// file nor makes the copy authoritative. A cached session is not a fresh
// relay authorization. The store requires an independent checkout inventory.
// Session or source changes, including writes after the last check and
// same-session ABA, are not fenced by staging; old writers remain live.
func (a *Agent) StageCurrentPolicy(ctx context.Context, target *privatestore.InstanceStore) error {
	selection, err := a.selectPolicyStage(ctx)
	if err != nil {
		return err
	}
	if target == nil {
		return ErrPolicyStageIdentity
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
	if err := stagePolicyCopy(target, source, selection.name, selection.checkpoint, selection.binding(instanceID)); err != nil {
		return err
	}
	if err := target.CheckLegacyDirectory(source); err != nil {
		return err
	}
	return a.recheckPolicyStage(ctx, selection)
}

// InspectCurrentPolicy compares a stage with the current source without
// authorizing it. An absent source differs from a present JSON null policy.
func (a *Agent) InspectCurrentPolicy(ctx context.Context, target *privatestore.InstanceStore) error {
	selection, err := a.selectPolicyStage(ctx)
	if err != nil {
		return err
	}
	if target == nil {
		return ErrPolicyStageIdentity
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
	if err := inspectPolicyCopy(target, source, selection.name, selection.checkpoint, selection.binding(instanceID)); err != nil {
		return err
	}
	if err := target.CheckLegacyDirectory(source); err != nil {
		return err
	}
	return a.recheckPolicyStage(ctx, selection)
}

// RecoverCurrentPolicyStage recovers only the exact pending transaction for
// the current device and its enrolled instance. A completed recovery remains
// a non-authoritative stage, even if the following source comparison fails.
func (a *Agent) RecoverCurrentPolicyStage(ctx context.Context, target *privatestore.InstanceStore, expected privatestore.PendingTransaction) error {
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
	before, err := readPolicyStageSnapshot(source, selection.name, selection.checkpoint)
	if err != nil {
		return err
	}
	binding := selection.binding(expected.InstanceID)
	name, replacement, err := policyStageRecord(binding, before.policy, before.checkpoint)
	if err != nil {
		return err
	}
	if name == selection.name || name == selection.checkpoint || name != expected.Record {
		return privatestore.ErrTransactionIdentityMismatch
	}
	if err := target.CheckLegacyDirectoryForRecovery(source, expected); err != nil {
		return err
	}
	if err := a.recheckPolicyStage(ctx, selection); err != nil {
		return err
	}
	err = target.RecoverWithReplacement(expected, replacement)
	if err != nil {
		return err
	}
	if err := target.CheckLegacyDirectory(source); err != nil {
		return err
	}
	after, err := readPolicyStageSnapshot(source, selection.name, selection.checkpoint)
	if err != nil {
		return err
	}
	if !samePolicyStageSnapshot(before, after) {
		return ErrPolicySourceChanged
	}
	if err := inspectPolicyCopy(target, source, selection.name, selection.checkpoint, binding); err != nil {
		return err
	}
	return a.recheckPolicyStage(ctx, selection)
}

// policyStageRecord binds both exact source values to the relay, user, device
// and enrolled instance, without making the staged copy authoritative.
func policyStageRecord(binding policyStageBinding, raw []byte, checkpoint policyStageCheckpoint) (string, []byte, error) {
	if !checkpoint.exists && len(checkpoint.raw) != 0 {
		return "", nil, errors.New("invalid absent checkpoint")
	}
	if !validPolicyStageBinding(binding) {
		return "", nil, errors.New("device policy staging identity is unavailable")
	}
	if len(raw) == 0 || len(raw) > policyStageLimit {
		return "", nil, errors.New("device policy exceeds staging limits")
	}
	if !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if err := argumentdigest.ValidateObjectMembersV1(raw); err != nil {
			return "", nil, errors.New("legacy device policy is ambiguous or exceeds staging limits")
		}
	}
	var policy localPolicy
	if err := json.Unmarshal(raw, &policy); err != nil {
		return "", nil, errors.New("legacy device policy is invalid")
	}
	if checkpoint.exists {
		if len(checkpoint.raw) == 0 || len(checkpoint.raw) > policyStageLimit {
			return "", nil, errors.New("chat checkpoint exceeds staging limits")
		}
		if !bytes.Equal(bytes.TrimSpace(checkpoint.raw), []byte("null")) {
			if err := argumentdigest.ValidateObjectMembersV1(checkpoint.raw); err != nil {
				return "", nil, errors.New("chat checkpoint is ambiguous or exceeds staging limits")
			}
		}
		if _, err := parseChatCheckpoint(checkpoint.raw, identity.Session{User: binding.User, Device: binding.Device}); err != nil {
			return "", nil, err
		}
	}
	header, err := json.Marshal(binding)
	const framing = 13 // header length, format marker, policy length, checkpoint-presence flag
	if err != nil || len(raw) > policyStageLimit-framing || len(checkpoint.raw) > policyStageLimit-framing-len(raw) || len(header) > policyStageLimit-framing-len(raw)-len(checkpoint.raw) {
		return "", nil, errors.New("device policy and checkpoint exceed staging limits")
	}
	// Keep the old identity-derived slot, but use a distinct binary frame.
	// A pre-existing policy-only stage never compares equal and fails closed.
	framed := make([]byte, framing+len(header)+len(raw)+len(checkpoint.raw))
	binary.BigEndian.PutUint32(framed, uint32(len(header)))
	copy(framed[4:], header)
	offset := 4 + len(header)
	copy(framed[offset:], "ACD2")
	offset += 4
	binary.BigEndian.PutUint32(framed[offset:], uint32(len(raw)))
	if checkpoint.exists {
		framed[offset+4] = 1
	}
	copy(framed[offset+5:], raw)
	copy(framed[offset+5+len(raw):], checkpoint.raw)
	return "device-policy-v1-" + key(string(header)) + ".json", framed, nil
}
