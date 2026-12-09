//go:build darwin || linux

package device

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"agentcommander.network/hostkit/privatestore"
	"golang.org/x/sys/unix"
)

type receiptStageFakeSource struct {
	exists  bool
	names   []string
	files   map[string][]byte
	listErr error
	readErr error
	onRead  func(string)
}

func (s *receiptStageFakeSource) ListNested(_ []string, _ int) ([]string, bool, error) {
	if s.listErr != nil {
		return nil, false, s.listErr
	}
	return append([]string(nil), s.names...), s.exists, nil
}
func (s *receiptStageFakeSource) ReadNestedEntry(_ []string, name string, _ int64) ([]byte, bool, error) {
	if s.onRead != nil {
		s.onRead(name)
	}
	if s.readErr != nil {
		return nil, false, s.readErr
	}
	raw, exists := s.files[name]
	return raw, exists, nil
}

func receiptBinding() policyStageBinding {
	return policyStageBinding{Version: 1, InstanceID: "instance", Relay: "https://relay.example", ServerID: "server", Pin: "pin", User: "owner", Device: "device"}
}

func decodeReceiptStageForTest(t *testing.T, raw []byte) (policyStageBinding, bool, map[string][]byte) {
	t.Helper()
	if len(raw) < 13 {
		t.Fatal("short stage")
	}
	header := int(binary.BigEndian.Uint32(raw))
	if header > len(raw)-13 {
		t.Fatal("bad header")
	}
	var binding policyStageBinding
	if err := json.Unmarshal(raw[4:4+header], &binding); err != nil {
		t.Fatal(err)
	}
	i := 4 + header
	if string(raw[i:i+4]) != "ACR1" {
		t.Fatal("bad frame")
	}
	i += 4
	exists := raw[i] == 1
	i++
	count := int(binary.BigEndian.Uint32(raw[i:]))
	i += 4
	values := make(map[string][]byte)
	for n := 0; n < count; n++ {
		if i > len(raw)-8 {
			t.Fatal("short entry")
		}
		nameLen, valueLen := int(binary.BigEndian.Uint32(raw[i:])), int(binary.BigEndian.Uint32(raw[i+4:]))
		i += 8
		if nameLen > len(raw)-i || valueLen > len(raw)-i-nameLen {
			t.Fatal("short data")
		}
		name := string(raw[i : i+nameLen])
		i += nameLen
		values[name] = bytes.Clone(raw[i : i+valueLen])
		i += valueLen
	}
	if i != len(raw) {
		t.Fatal("trailing stage bytes")
	}
	return binding, exists, values
}

func TestReceiptStagePreservesBytesInventoryAndBinding(t *testing.T) {
	source := &receiptStageFakeSource{exists: true, names: []string{".lock", "UPPER.JSON", "prior.json", ".next-temp"}, files: map[string][]byte{
		"UPPER.JSON": []byte("malformed\x00receipt"), "prior.json": []byte(" {\"status\":\"started\"}\n"),
	}}
	snapshot, err := readReceiptStageSnapshot(context.Background(), source, []string{"user", "device-action-receipts"})
	if err != nil {
		t.Fatal(err)
	}
	name, raw, err := receiptStageRecord(receiptBinding(), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	binding, exists, entries := decodeReceiptStageForTest(t, raw)
	if binding != receiptBinding() || !exists || !reflect.DeepEqual(entries, source.files) {
		t.Fatal("stage changed bytes or binding")
	}
	other := receiptBinding()
	other.User = "other"
	otherName, _, err := receiptStageRecord(other, snapshot)
	if err != nil || otherName == name {
		t.Fatal("distinct identity shared a stage")
	}
	missing := &receiptStageFakeSource{}
	absent, err := readReceiptStageSnapshot(context.Background(), missing, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, absentRaw, err := receiptStageRecord(binding, absent)
	if err != nil {
		t.Fatal(err)
	}
	empty := &receiptStageFakeSource{exists: true}
	emptySnapshot, err := readReceiptStageSnapshot(context.Background(), empty, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, emptyRaw, err := receiptStageRecord(binding, emptySnapshot)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(absentRaw, emptyRaw) {
		t.Fatal("absent and empty ledger were conflated")
	}
}

func TestReceiptStageReplayMismatchAndChangingSource(t *testing.T) {
	source := &receiptStageFakeSource{exists: true, names: []string{"prior.json"}, files: map[string][]byte{"prior.json": []byte("one")}}
	store := &policyStageMemoryStore{}
	ctx := context.Background()
	binding := receiptBinding()
	if err := stageReceiptCopy(ctx, store, source, nil, binding); err != nil {
		t.Fatal(err)
	}
	if err := stageReceiptCopy(ctx, store, source, nil, binding); err != nil {
		t.Fatalf("replay: %v", err)
	}
	if err := inspectReceiptCopy(ctx, store, source, nil, binding); err != nil {
		t.Fatal(err)
	}
	original := bytes.Clone(store.raw)
	source.files["prior.json"] = []byte("two")
	if err := stageReceiptCopy(ctx, store, source, nil, binding); !errors.Is(err, ErrReceiptStageMismatch) {
		t.Fatalf("changed replay: %v", err)
	}
	if !bytes.Equal(original, store.raw) {
		t.Fatal("mismatched stage was replaced")
	}
	source.files["prior.json"] = []byte("one")
	changing := &policyStageMemoryStore{beforeCommit: func() { source.files["prior.json"] = []byte("changed") }}
	if err := stageReceiptCopy(ctx, changing, source, nil, binding); !errors.Is(err, ErrReceiptSourceChanged) {
		t.Fatalf("write race: %v", err)
	}
	source.files["prior.json"] = []byte("one")
	changing = &policyStageMemoryStore{beforeCommit: func() { source.names = append(source.names, ".next-temp") }}
	if err := stageReceiptCopy(ctx, changing, source, nil, binding); !errors.Is(err, ErrReceiptSourceChanged) {
		t.Fatalf("inventory race: %v", err)
	}
}

func TestReceiptStageRejectsAmbiguityAndBounds(t *testing.T) {
	ctx := context.Background()
	for _, names := range [][]string{{"prior.json", "PRIOR.JSON"}, {"é.json"}, {"bad\n.json"}, {"same.json", "same.json"}} {
		source := &receiptStageFakeSource{exists: true, names: names, files: map[string][]byte{"prior.json": []byte("x"), "PRIOR.JSON": []byte("x"), "é.json": []byte("x"), "same.json": []byte("x")}}
		if _, err := readReceiptStageSnapshot(ctx, source, nil); err == nil {
			t.Fatalf("accepted ambiguous inventory %q", names)
		}
	}
	tooMany := &receiptStageFakeSource{exists: true, names: make([]string, receiptStageCountLimit+1)}
	if _, err := readReceiptStageSnapshot(ctx, tooMany, nil); !errors.Is(err, ErrReceiptStageInvalid) {
		t.Fatalf("count: %v", err)
	}
	large := &receiptStageFakeSource{exists: true, names: []string{"large.json"}, files: map[string][]byte{"large.json": make([]byte, receiptStageEntryLimit+1)}}
	if _, err := readReceiptStageSnapshot(ctx, large, nil); !errors.Is(err, ErrReceiptStageInvalid) {
		t.Fatalf("entry: %v", err)
	}
	big := &receiptStageFakeSource{exists: true, files: make(map[string][]byte)}
	shared := make([]byte, receiptStageEntryLimit)
	for i := 0; i < 65; i++ {
		name := fmt.Sprintf("%03d.json", i)
		big.names = append(big.names, name)
		big.files[name] = shared
	}
	if _, err := readReceiptStageSnapshot(ctx, big, nil); !errors.Is(err, ErrReceiptStageInvalid) {
		t.Fatalf("aggregate: %v", err)
	}
	vanished := &receiptStageFakeSource{exists: true, names: []string{"missing.json"}, files: map[string][]byte{}}
	if _, err := readReceiptStageSnapshot(ctx, vanished, nil); !errors.Is(err, ErrReceiptSourceChanged) {
		t.Fatalf("vanished entry: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := readReceiptStageSnapshot(canceled, vanished, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	during, stop := context.WithCancel(ctx)
	readCanceled := &receiptStageFakeSource{exists: true, names: []string{"one.json"}, files: map[string][]byte{"one.json": []byte("x")}, onRead: func(string) { stop() }}
	target := &policyStageMemoryStore{}
	if err := stageReceiptCopy(during, target, readCanceled, nil, receiptBinding()); !errors.Is(err, context.Canceled) || target.exists {
		t.Fatalf("canceled read wrote stage: %v", err)
	}
}

func TestReceiptStageRecordFramingBoundary(t *testing.T) {
	binding := receiptBinding()
	header, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := receiptStageSnapshot{exists: true}
	shared := make([]byte, receiptStageEntryLimit)
	for i := 0; i < 63; i++ {
		snapshot.receipts = append(snapshot.receipts, stagedReceipt{name: fmt.Sprintf("%03d.json", i), raw: shared})
	}
	framing := 13 + len(header) + 64*(8+len("000.json"))
	last := receiptStageLimit - framing - 63*receiptStageEntryLimit
	if last < 0 || last > receiptStageEntryLimit {
		t.Fatalf("invalid boundary fixture: %d", last)
	}
	snapshot.receipts = append(snapshot.receipts, stagedReceipt{name: "063.json", raw: make([]byte, last)})
	_, raw, err := receiptStageRecord(binding, snapshot)
	if err != nil || len(raw) != receiptStageLimit {
		t.Fatalf("boundary %d: %v", len(raw), err)
	}
	snapshot.receipts[len(snapshot.receipts)-1].raw = make([]byte, last+1)
	if _, _, err := receiptStageRecord(binding, snapshot); !errors.Is(err, ErrReceiptStageInvalid) {
		t.Fatalf("oversized frame: %v", err)
	}
}

func TestStageCurrentActionReceiptsPreservesRealLegacyFiles(t *testing.T) {
	a, store, roots, _ := policyStageFixture(t)
	ctx := context.Background()
	ledger := filepath.Join(a.cfg.Dir, key(a.creds.Session.User), "device-action-receipts")
	if err := os.MkdirAll(ledger, 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"prior.json": []byte(" {\"status\":\"started\"}\n"), "UPPER.JSON": []byte("unparsed raw data\x00"), ".lock": nil}
	for name, raw := range files {
		if err := os.WriteFile(filepath.Join(ledger, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.StageCurrentActionReceipts(ctx, store); err != nil {
		t.Fatal(err)
	}
	if err := a.StageCurrentActionReceipts(ctx, store); err != nil {
		t.Fatalf("replay: %v", err)
	}
	id, err := store.InstanceID()
	if err != nil {
		t.Fatal(err)
	}
	selection, err := a.selectPolicyStage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	source, err := privatestore.OpenLegacyDirectory(a.cfg.Dir)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := readReceiptStageSnapshot(ctx, source, receiptStageComponents(selection))
	source.Close()
	if err != nil {
		t.Fatal(err)
	}
	name, expected, err := receiptStageRecord(selection.binding(id), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	stored, exists, err := store.ReadEntry(name, receiptStageLimit)
	if err != nil || !exists || !bytes.Equal(stored, expected) {
		t.Fatalf("stage mismatch: %v", err)
	}
	_, present, entries := decodeReceiptStageForTest(t, stored)
	if !present || len(entries) != 2 || !bytes.Equal(entries["prior.json"], files["prior.json"]) || !bytes.Equal(entries["UPPER.JSON"], files["UPPER.JSON"]) {
		t.Fatal("legacy bytes changed")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = privatestore.OpenInstanceStore(a.cfg.Dir, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := a.InspectCurrentActionReceipts(ctx, store); err != nil {
		t.Fatal(err)
	}
	for name, expected := range files {
		got, err := os.ReadFile(filepath.Join(ledger, name))
		if err != nil || !bytes.Equal(got, expected) {
			t.Fatal("legacy source changed")
		}
	}
	names, err := os.ReadDir(ledger)
	if err != nil || len(names) != len(files) {
		t.Fatalf("stage wrote into legacy directory: %v", err)
	}
}

func TestStageCurrentActionReceiptsRealSourceAndRestart(t *testing.T) {
	a, store, roots, _ := policyStageFixture(t)
	ctx := context.Background()
	if err := a.InspectCurrentActionReceipts(ctx, store); !errors.Is(err, ErrReceiptStageMissing) {
		t.Fatalf("missing stage: %v", err)
	}
	if err := a.StageCurrentActionReceipts(ctx, store); err != nil {
		t.Fatal(err)
	}
	if err := a.InspectCurrentActionReceipts(ctx, store); err != nil {
		t.Fatal(err)
	}
	ledger := filepath.Join(a.cfg.Dir, key(a.creds.Session.User), "device-action-receipts")
	if err := os.MkdirAll(ledger, 0700); err != nil {
		t.Fatal(err)
	}
	if err := a.InspectCurrentActionReceipts(ctx, store); !errors.Is(err, ErrReceiptStageMismatch) {
		t.Fatalf("missing vs empty: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := privatestore.OpenInstanceStore(a.cfg.Dir, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := a.StageCurrentActionReceipts(ctx, store); !errors.Is(err, ErrReceiptStageMismatch) {
		t.Fatalf("changed stage overwritten: %v", err)
	}
}

func TestStageCurrentActionReceiptsRejectsUnsafeSource(t *testing.T) {
	for _, kind := range []string{"symlink", "fifo", "public", "ledger-symlink"} {
		t.Run(kind, func(t *testing.T) {
			a, store, _, _ := policyStageFixture(t)
			ledger := filepath.Join(a.cfg.Dir, key(a.creds.Session.User), "device-action-receipts")
			if kind == "ledger-symlink" {
				if err := os.MkdirAll(filepath.Dir(ledger), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("missing", ledger); err != nil {
					t.Fatal(err)
				}
				if err := a.StageCurrentActionReceipts(context.Background(), store); err == nil {
					t.Fatal("accepted dangling ledger")
				}
				return
			}
			if err := os.MkdirAll(ledger, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(ledger, "prior.json")
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink("missing", path)
			case "fifo":
				err = unix.Mkfifo(path, 0600)
			case "public":
				err = os.WriteFile(path, []byte("data"), 0644)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := a.StageCurrentActionReceipts(context.Background(), store); err == nil {
				t.Fatalf("accepted %s", kind)
			}
		})
	}
}

func TestReceiptStageRejectsWrongProtectedInstance(t *testing.T) {
	a, _, roots, _ := policyStageFixture(t)
	other := filepath.Join(filepath.Dir(a.cfg.Dir), "other")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := privatestore.InitializeInstanceStore(other, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := a.StageCurrentActionReceipts(context.Background(), store); !errors.Is(err, privatestore.ErrInstanceReplaced) {
		t.Fatalf("wrong instance accepted: %v", err)
	}
}

func TestRecoverCurrentActionReceiptStageAcrossRestart(t *testing.T) {
	for _, stage := range []string{"intent", "record"} {
		t.Run(stage, func(t *testing.T) {
			a, store, _, home := policyStageFixture(t)
			ctx := context.Background()
			ledger := filepath.Join(a.cfg.Dir, key(a.creds.Session.User), "device-action-receipts")
			if err := os.MkdirAll(ledger, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(ledger, "prior.json")
			original := []byte(" {\"status\":\"started\"}\n")
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			id, err := store.InstanceID()
			if err != nil {
				t.Fatal(err)
			}
			selection, err := a.selectPolicyStage(ctx)
			if err != nil {
				t.Fatal(err)
			}
			source, err := privatestore.OpenLegacyDirectory(a.cfg.Dir)
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := readReceiptStageSnapshot(ctx, source, receiptStageComponents(selection))
			source.Close()
			if err != nil {
				t.Fatal(err)
			}
			name, _, err := receiptStageRecord(selection.binding(id), snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			pathToFault := filepath.Join(home, ".agent-commander", "security", "instances", id, ".transaction")
			if stage == "record" {
				pathToFault = filepath.Join(home, ".agent-commander", "security", "instances", id, name)
			}
			var armed, triggered atomic.Bool
			roots := func() ([]string, error) {
				if armed.Load() {
					if _, err := os.Lstat(pathToFault); err == nil {
						triggered.Store(true)
						return nil, errors.New("injected inventory failure")
					}
				}
				return []string{a.cfg.Dir}, nil
			}
			store, err = privatestore.OpenInstanceStore(a.cfg.Dir, roots)
			if err != nil {
				t.Fatal(err)
			}
			armed.Store(true)
			err = a.StageCurrentActionReceipts(ctx, store)
			armed.Store(false)
			if err == nil || !triggered.Load() {
				t.Fatalf("did not interrupt %s: %v", stage, err)
			}
			pending, exists, err := store.Pending()
			if err != nil || !exists {
				t.Fatalf("pending: %t %v", exists, err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			store, err = privatestore.OpenInstanceStore(a.cfg.Dir, roots)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			wrong := pending
			wrong.Record = "other-feature.json"
			if err := a.RecoverCurrentActionReceiptStage(ctx, store, wrong); !errors.Is(err, privatestore.ErrTransactionIdentityMismatch) {
				t.Fatalf("wrong pending identity: %v", err)
			}
			if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := a.RecoverCurrentActionReceiptStage(ctx, store, pending); !errors.Is(err, privatestore.ErrTransactionConflict) {
				t.Fatalf("changed source recovered: %v", err)
			}
			if _, exists, err := store.Pending(); err != nil || !exists {
				t.Fatalf("conflict cleared intent: %v", err)
			}
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			if err := a.RecoverCurrentActionReceiptStage(ctx, store, pending); err != nil {
				t.Fatal(err)
			}
			if err := a.InspectCurrentActionReceipts(ctx, store); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReceiptStageRejectsInvalidSession(t *testing.T) {
	a, store, _, _ := policyStageFixture(t)
	a.creds.Session.AccessToken = ""
	if err := a.StageCurrentActionReceipts(context.Background(), store); !errors.Is(err, ErrPolicyStageIdentity) {
		t.Fatalf("invalid session: %v", err)
	}
	if err := a.StageCurrentActionReceipts(nil, store); !errors.Is(err, ErrPolicyStageIdentity) {
		t.Fatalf("nil context: %v", err)
	}
	if strings.Contains(ErrReceiptStageInvalid.Error(), a.cfg.Dir) {
		t.Fatal("error exposes source path")
	}
}

func TestReceiptStageDetectsSessionChangeAfterWrite(t *testing.T) {
	a, store, _, home := policyStageFixture(t)
	ctx := context.Background()
	id, err := store.InstanceID()
	if err != nil {
		t.Fatal(err)
	}
	selection, err := a.selectPolicyStage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	name, _, err := receiptStageRecord(selection.binding(id), receiptStageSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	stagePath := filepath.Join(home, ".agent-commander", "security", "instances", id, name)
	var armed, changed atomic.Bool
	roots := func() ([]string, error) {
		if armed.Load() && !changed.Load() {
			if _, err := os.Lstat(stagePath); err == nil {
				a.mu.Lock()
				a.creds.Session.User = "other-owner"
				a.mu.Unlock()
				changed.Store(true)
			}
		}
		return []string{a.cfg.Dir}, nil
	}
	store, err = privatestore.OpenInstanceStore(a.cfg.Dir, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	armed.Store(true)
	err = a.StageCurrentActionReceipts(ctx, store)
	armed.Store(false)
	if !changed.Load() || !errors.Is(err, ErrPolicySourceChanged) {
		t.Fatalf("session change accepted: %v", err)
	}
}
