package harness

import (
	"context"
	"os"
	"os/exec"
	"reflect"
	"slices"
)

// syncCatalog follows only the locally committed proof. Missing, invalid, or
// older state leaves the active entries in place. On startup these are builtins.
func (m *Monitor) syncCatalog() {
	if m.catalogStateDir == "" {
		return
	}
	m.catalogMu.Lock()
	defer m.catalogMu.Unlock()
	sourcePath, proofPath, lockPath := signedCatalogPaths(m.catalogStateDir)
	if checkCatalogDirectories(proofPath, false) != nil || checkCatalogRegularFile(lockPath) != nil {
		m.catalogFiles = [2]os.FileInfo{}
		return
	}
	var files [2]os.FileInfo
	for i, path := range []string{sourcePath, proofPath} {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || !ownedCatalogPath(info) {
			m.catalogFiles = [2]os.FileInfo{}
			return
		}
		files[i] = info
	}
	if sameCatalogFile(files[0], m.catalogFiles[0]) && sameCatalogFile(files[1], m.catalogFiles[1]) {
		return
	}
	source, err := readCatalogSource(sourcePath)
	if err != nil {
		return
	}
	key, fingerprint, err := source.publisher()
	if err != nil {
		return
	}
	proof, err := readCatalogProof(proofPath)
	if err != nil {
		return
	}
	receipt, entries, err := proof.verify(key, fingerprint)
	if err != nil || source.Receipt == nil || receipt != *source.Receipt {
		return
	}
	m.catalogFiles = files
	m.applyCatalog(receipt, entries)
}

func sameCatalogFile(current, previous os.FileInfo) bool {
	return previous != nil && os.SameFile(current, previous) &&
		current.Size() == previous.Size() && current.ModTime().Equal(previous.ModTime()) && current.Mode() == previous.Mode()
}

func (m *Monitor) applyCatalog(receipt SignedCatalogReceipt, entries []Entry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current := m.catalogReceipt
	if m.ctx.Err() != nil || receipt.Revision <= current.Revision ||
		current.Revision != 0 && receipt.PublisherKeySHA256 != current.PublisherKeySHA256 {
		return
	}
	m.catalogReceipt = receipt
	previous := make(map[string]Entry, len(m.entries))
	for _, entry := range m.entries {
		previous[entry.ID] = entry
	}
	changed := !slices.EqualFunc(m.entries, entries, func(a, b Entry) bool { return a.ID == b.ID })
	m.entries = entries
	for _, entry := range entries {
		if old, ok := previous[entry.ID]; !ok || !reflect.DeepEqual(old, entry) {
			status, hadStatus := m.statuses[entry.ID]
			sameProbe := ok && sameCatalogProbe(old, entry)
			m.invalidateCatalogEntryLocked(entry.ID, sameProbe)
			if hadStatus {
				metadata := catalogEntryStatus(entry, m.settingsFor(entry.ID))
				if sameProbe {
					status.Name, status.Vendor, status.Group, status.Website = entry.Name, entry.Vendor, entry.Group, entry.Website
					status.Models = entry.Models
					metadata = status
				}
				m.statuses[entry.ID] = metadata
			}
			m.entryGenerations[entry.ID] = receipt.Revision
			m.pending[entry.ID] = true
			changed = true
		}
		delete(previous, entry.ID)
	}
	for id := range previous {
		m.invalidateCatalogEntryLocked(id, false)
	}
	if changed {
		if m.loaded {
			m.broadcastLocked(m.snapshotLocked())
		}
		wakeMonitor(m.pathsChanged)
	}
}

func sameCatalogProbe(old, next Entry) bool {
	old.Name, old.Vendor, old.Group, old.Website, old.Models = next.Name, next.Vendor, next.Group, next.Website, next.Models
	return reflect.DeepEqual(old, next)
}

func (m *Monitor) invalidateCatalogEntryLocked(id string, preserveCredential bool) {
	delete(m.entryGenerations, id)
	if cancel := m.probeCancels[id]; cancel != nil {
		cancel()
	}
	delete(m.statuses, id)
	delete(m.prints, id)
	delete(m.pending, id)
	delete(m.again, id)
	switch id {
	case "codex":
		if m.cancelCodexAccount != nil {
			m.cancelCodexAccount()
			m.cancelCodexAccount = nil
		}
		if !preserveCredential {
			m.recordCredentialObservation(&m.codexObservation, CredentialObservation{})
		}
	case "claude":
		if !preserveCredential {
			m.recordCredentialObservation(&m.claudeObservation, CredentialObservation{})
		}
	}
}

// Serialize the final check and tmux dispatch with source configuration and
// revision commits. Fetches happen outside this lock.
func (m *Monitor) lockCatalogDispatch(ctx context.Context) (func(), error) {
	if m.catalogStateDir == "" {
		return func() {}, nil
	}
	_, _, lock := signedCatalogPaths(m.catalogStateDir)
	return lockSignedCatalog(ctx, lock)
}

type catalogProbeStartKey struct{}

func (m *Monitor) catalogProbeContext(ctx context.Context, e Entry, generation uint64) context.Context {
	if m.catalogStateDir == "" {
		return ctx
	}
	start := func(childCtx context.Context, cmd *exec.Cmd) error {
		return m.withCatalogEntry(childCtx, e, generation, cmd.Start)
	}
	return context.WithValue(ctx, catalogProbeStartKey{}, start)
}

func startCatalogProbe(ctx context.Context, cmd *exec.Cmd) error {
	if start, ok := ctx.Value(catalogProbeStartKey{}).(func(context.Context, *exec.Cmd) error); ok {
		return start(ctx, cmd)
	}
	return cmd.Start()
}

func (m *Monitor) withCatalogEntry(ctx context.Context, expected Entry, generation uint64, dispatch func() error) error {
	unlock, err := m.lockCatalogDispatch(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	m.syncCatalog()
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ctx.Err(); err != nil {
		return err
	}
	current, ok := m.entryLocked(expected.ID)
	if !ok {
		return ErrUnknown
	}
	if m.entryGenerations[expected.ID] != generation || !reflect.DeepEqual(current, expected) {
		return errCatalogEntryChanged
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return dispatch()
}
