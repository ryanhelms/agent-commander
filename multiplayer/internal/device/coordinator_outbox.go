package device

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const coordinatorSnapshotLimit = 32 << 10 // At most 32 child receipts.

func (m *Manager) coordinatorOutboxDir() string {
	return filepath.Join(m.cfg.Dir, "coordinator-outbox")
}

// The detached agent is fenced. Scan before committing an edit that disables
// or removes the relay, so a crash always leaves a replayable source.
func (m *Manager) retireCoordinatorJournal(id string) error {
	root := filepath.Join(m.cfg.Dir, "servers", id)
	accounts, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	ready := false
	defer func() {
		if ready {
			select {
			case m.coordinatorOutboxWake <- struct{}{}:
			default:
			}
		}
	}()
	for _, account := range accounts {
		if !account.IsDir() || !coordinatorSourceID.MatchString(account.Name()) {
			continue
		}
		dir := filepath.Join(root, account.Name(), "submissions")
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			if !entry.Type().IsRegular() {
				return errors.New("unexpected coordinator submission file type")
			}
			path := filepath.Join(dir, entry.Name())
			record, err := readSendRecord(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			op := record.Coordinator
			if op == nil {
				continue
			}
			if !ready {
				if err := privateDir(m.coordinatorOutboxDir()); err != nil {
					return err
				}
				// Make the outbox directory itself durable before releasing
				// any source. The atomic file writer syncs its contents.
				if err := syncDirectory(m.cfg.Dir); err != nil {
					return err
				}
				ready = true
			}
			next := op.withUnresolvedState("delivery_unknown")
			if err := m.spoolCoordinatorOperation(next); err != nil {
				return err
			}
			if next != op {
				record.Coordinator = next
				if err := save(path, &record); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (m *Manager) spoolCoordinatorOperation(op *coordinatorOperation) error {
	raw, err := json.Marshal(op)
	if err != nil {
		return err
	}
	if len(raw) > coordinatorSnapshotLimit {
		return errors.New("coordinator operation snapshot exceeds outbox limit")
	}
	path := filepath.Join(m.coordinatorOutboxDir(), key(string(raw)))
	m.coordinatorOutboxMu.Lock()
	defer m.coordinatorOutboxMu.Unlock()
	for _, suffix := range []string{".rejected", ".json"} {
		existing, err := readCoordinatorSnapshot(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !bytes.Equal(existing, raw) {
			return errors.New("coordinator outbox snapshot differs from its content identity")
		}
		return syncDirectory(m.coordinatorOutboxDir())
	}
	return writePrivateFile(path+".json", func(w io.Writer) error {
		_, err := w.Write(raw)
		return err
	})
}

func (m *Manager) runCoordinatorOutbox(ctx context.Context) {
	defer close(m.coordinatorOutboxDone)
	client, closeIdle := commanderUnixClientWithDial(m.cfg.CommanderSocket, m.cfg.retirementDial)
	defer closeIdle()
	retry := time.NewTicker(5 * time.Second)
	defer retry.Stop()
	for ctx.Err() == nil {
		m.publishCoordinatorOutbox(ctx, client)
		select {
		case <-ctx.Done():
			return
		case <-m.coordinatorOutboxWake:
		case <-retry.C:
		}
	}
}

func (m *Manager) publishCoordinatorOutbox(ctx context.Context, client *http.Client) {
	dir := m.coordinatorOutboxDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		name := entry.Name()
		if !entry.Type().IsRegular() || filepath.Ext(name) != ".json" {
			continue
		}
		path := filepath.Join(dir, name)
		raw, err := readCoordinatorSnapshot(path)
		if err != nil {
			continue
		}
		if len(raw) > coordinatorSnapshotLimit || !json.Valid(raw) || key(string(raw))+".json" != name {
			m.finishCoordinatorSnapshot(path, "invalid snapshot")
			continue
		}
		status, err := postCoordinatorOperation(ctx, client, raw)
		if err != nil {
			// A transport outage affects the shared owner socket.
			return
		}
		switch status {
		case http.StatusOK:
			m.finishCoordinatorSnapshot(path, "")
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict,
			http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
			m.finishCoordinatorSnapshot(path, fmt.Sprintf("owner status %d", status))
		default:
			// An unavailable cache or older owner service can recover.
			return
		}
	}
}

func readCoordinatorSnapshot(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, coordinatorSnapshotLimit+1))
}

func (m *Manager) finishCoordinatorSnapshot(path, rejection string) {
	m.coordinatorOutboxMu.Lock()
	defer m.coordinatorOutboxMu.Unlock()
	var err error
	if rejection == "" {
		err = os.Remove(path)
	} else {
		rejected := strings.TrimSuffix(path, ".json")
		target := rejected + ".rejected"
		if _, statErr := os.Lstat(target); statErr == nil {
			target = rejected + "-" + newID() + ".rejected"
		} else if !errors.Is(statErr, os.ErrNotExist) {
			m.logger().Warn("coordinator_outbox_finalize", "err", errText(statErr))
			return
		}
		err = os.Rename(path, target)
		if err == nil {
			m.logger().Warn("coordinator_outbox_rejected", "snapshot", filepath.Base(path), "reason", rejection)
		}
	}
	if err == nil {
		err = syncDirectory(m.coordinatorOutboxDir())
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		m.logger().Warn("coordinator_outbox_finalize", "err", errText(err))
	}
}
