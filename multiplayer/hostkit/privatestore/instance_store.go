//go:build darwin || linux

package privatestore

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

var (
	ErrInstanceStoreUninitialized    = errors.New("instance security store is not initialized")
	ErrInstanceStoreInitialized      = errors.New("instance security store is already initialized")
	ErrInstanceStoreRecoveryRequired = errors.New("instance security store requires recovery")
	// ErrInstanceStoreOutcomeUncertain indicates that initialization or recovery
	// was attempted and may have changed instance state or filesystem metadata.
	// It does not establish that a change occurred or identify its phase.
	ErrInstanceStoreOutcomeUncertain = errors.New("instance security store outcome requires reconciliation")
)

const instanceMarker = "instance.marker"
const instanceKey = ".instance-key"

type storeMarker struct {
	Version    int    `json:"version"`
	RegistryID string `json:"registry_id"`
	InstanceID string `json:"instance_id"`
	Revision   string `json:"revision"`
}

// InitializeInstanceStore explicitly reserves and creates a store for an
// already initialized registry. Pending initialization requires explicit
// recovery; an active instance must instead be opened after reconciliation.
// After the internal operation starts, every error also matches
// ErrInstanceStoreOutcomeUncertain, even when no change occurred. Callers must
// inspect and reconcile before deciding whether to retry. The marker does not
// establish what changed, and its absence says nothing about prior state or
// concurrent actors. Check the marker before interpreting an underlying busy
// or initialized error. Returned causes remain accessible through errors.Is/As.
// This does not establish current-policy fencing or worker isolation.
func InitializeInstanceStore(stateDir string, roots CheckoutRoots) (*InstanceStore, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return instanceStoreMutationOutcome(func() (*Directory, error) {
		return initializeInstanceStore(home, stateDir, roots, nil)
	}, newInstanceStore)
}

// OpenInstanceStore opens only an active, already initialized store. It never
// creates a missing registry directory, lock, store or marker. Placement is
// checked before opening each existing lock. CheckoutRoots must supply an
// independently complete and current inventory; this API cannot prove its
// completeness or exclude unknown checkouts. Registry and store locks are not nested.
// It checks the state directory and marker, but does not fence subsequent
// registry/policy changes. Individual record writes have no persistent
// uncertainty latch; policy and credential consumers must not rely on this
// API for admission until a higher-level durable recovery protocol exists.
func OpenInstanceStore(stateDir string, roots CheckoutRoots) (*InstanceStore, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir, err := openInstanceStore(home, stateDir, roots)
	if err != nil {
		return nil, err
	}
	return newInstanceStore(dir)
}

// RecoverInstanceStore explicitly completes a pending initialization. It may
// create a missing directory or marker only if the directory contains no
// records. Existing data and mismatched markers are never replaced.
// After the internal operation starts, every error also matches
// ErrInstanceStoreOutcomeUncertain, even when no change occurred. Callers must
// inspect and reconcile before deciding whether to retry. The marker does not
// establish what changed, and its absence says nothing about prior state or
// concurrent actors. Check the marker before interpreting an underlying busy
// or initialized error. Returned causes remain accessible through errors.Is/As.
func RecoverInstanceStore(stateDir string, roots CheckoutRoots) (*InstanceStore, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return instanceStoreMutationOutcome(func() (*Directory, error) {
		return recoverInstanceStore(home, stateDir, roots)
	}, newInstanceStore)
}

// instanceStoreMutationOutcome marks errors after an operation capable of
// creating state begins; it does not infer a particular commit phase. prepare
// returns a directory only on success. finish owns that directory and returns
// a store only on success, closing the directory on failure.
func instanceStoreMutationOutcome(prepare func() (*Directory, error), finish func(*Directory) (*InstanceStore, error)) (*InstanceStore, error) {
	dir, err := prepare()
	if err != nil {
		return nil, errors.Join(ErrInstanceStoreOutcomeUncertain, err)
	}
	store, err := finish(dir)
	if err != nil {
		return nil, errors.Join(ErrInstanceStoreOutcomeUncertain, err)
	}
	return store, nil
}

func withInstanceRegistry(home string, roots CheckoutRoots, fn func(*InstanceRegistry) error) error {
	return withInstanceRegistryMode(home, roots, true, fn)
}

func withInstanceRegistryMode(home string, roots CheckoutRoots, create bool, fn func(*InstanceRegistry) error) error {
	r, err := openInstanceRegistryMode(home, roots, create)
	if err != nil {
		return err
	}
	if err := r.Confirm(); err != nil {
		return errors.Join(err, r.Close())
	}
	err = fn(r)
	return errors.Join(err, r.Close())
}

// storeRecordLocked requires the registry mutex and verifies the current path.
func (r *InstanceRegistry) storeRecordLocked(stateDir string) (registrySnapshot, instanceRecord, error) {
	snapshot, err := r.load()
	if err != nil {
		return registrySnapshot{}, instanceRecord{}, err
	}
	if !r.confirmed {
		return registrySnapshot{}, instanceRecord{}, ErrRegistryConfirmationRequired
	}
	path, identity, f, err := openInstanceIdentity(stateDir)
	if err != nil {
		return registrySnapshot{}, instanceRecord{}, err
	}
	defer f.Close()
	id, err := matchInstance(snapshot, path, identity)
	if err != nil {
		return registrySnapshot{}, instanceRecord{}, err
	}
	if err := verifyInstancePath(path, f); err != nil {
		return registrySnapshot{}, instanceRecord{}, err
	}
	for _, record := range snapshot.Instances {
		if record.ID == id {
			return snapshot, record, nil
		}
	}
	return registrySnapshot{}, instanceRecord{}, ErrRegistryCorrupt
}

func (r *InstanceRegistry) storeRecord(stateDir string) (registrySnapshot, instanceRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.storeRecordLocked(stateDir)
}

func (r *InstanceRegistry) transitionStore(stateDir, from, to, revision, keyDigest string) (registrySnapshot, instanceRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	snapshot, record, err := r.storeRecordLocked(stateDir)
	if err != nil {
		return registrySnapshot{}, instanceRecord{}, err
	}
	if record.StoreState != from {
		if record.StoreState == "active" {
			return registrySnapshot{}, instanceRecord{}, ErrInstanceStoreInitialized
		}
		return registrySnapshot{}, instanceRecord{}, ErrInstanceStoreRecoveryRequired
	}
	if from == "pending" && record.StoreRevision != revision {
		return registrySnapshot{}, instanceRecord{}, ErrInstanceStoreRecoveryRequired
	}
	if from == "" {
		record.StoreRevision = revision
	}
	path, identity, stateFile, err := openInstanceIdentity(stateDir)
	if err != nil {
		return registrySnapshot{}, instanceRecord{}, err
	}
	defer stateFile.Close()
	if path != record.Path || identity != record.Identity {
		return registrySnapshot{}, instanceRecord{}, ErrInstanceReplaced
	}
	err = r.dir.UpdateAtomic("instances.json", registryLimit, func(raw []byte, exists bool) ([]byte, error) {
		if !exists {
			return nil, ErrRegistryRecoveryRequired
		}
		current, err := parseSnapshot(raw, snapshot.RegistryID)
		if err != nil {
			return nil, err
		}
		for i := range current.Instances {
			entry := &current.Instances[i]
			if entry.ID != record.ID {
				continue
			}
			if entry.Path != record.Path || entry.Identity != record.Identity || entry.StoreState != from || from == "pending" && entry.StoreRevision != revision {
				return nil, ErrInstanceStoreRecoveryRequired
			}
			if err := verifyInstancePath(path, stateFile); err != nil {
				return nil, err
			}
			entry.StoreState, entry.StoreRevision, entry.KeyDigest = to, revision, keyDigest
			return json.Marshal(current)
		}
		return nil, ErrRegistryCorrupt
	})
	if err != nil {
		if errors.Is(err, ErrWriteUncertain) {
			r.confirmed = false
		}
		return registrySnapshot{}, instanceRecord{}, err
	}
	if err := verifyInstancePath(path, stateFile); err != nil {
		r.confirmed = false
		return registrySnapshot{}, instanceRecord{}, errors.Join(ErrWriteUncertain, err)
	}
	record.StoreState, record.StoreRevision, record.KeyDigest = to, revision, keyDigest
	return snapshot, record, nil
}

func initializeInstanceStore(home, stateDir string, roots CheckoutRoots, checkpoint func(string) error) (*Directory, error) {
	step := func(name string) error {
		if checkpoint != nil {
			return checkpoint(name)
		}
		return nil
	}
	revision, err := newInstanceID()
	if err != nil {
		return nil, err
	}
	var snapshot registrySnapshot
	var record instanceRecord
	err = withInstanceRegistry(home, roots, func(r *InstanceRegistry) error {
		if _, err := r.Enroll(stateDir); err != nil {
			return err
		}
		var err error
		snapshot, record, err = r.transitionStore(stateDir, "", "pending", revision, "")
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := step("pending"); err != nil {
		return nil, err
	}
	dir, err := createInstanceNamespace(home, record.ID, roots, true)
	if err != nil {
		return nil, err
	}
	if err := step("directory"); err != nil {
		dir.Close()
		return nil, err
	}
	marker, err := json.Marshal(storeMarker{1, snapshot.RegistryID, record.ID, revision})
	if err == nil {
		err = dir.WriteAtomic(instanceMarker, marker)
	}
	closeErr := dir.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err := step("marker"); err != nil {
		return nil, err
	}
	dir, err = openInstanceNamespace(home, record.ID, roots)
	if err != nil {
		return nil, err
	}
	err = createInstanceKey(dir)
	var keyDigest string
	if err == nil {
		keyDigest, err = instanceKeyDigest(dir)
	}
	closeErr = dir.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err := step("key"); err != nil {
		return nil, err
	}
	err = withInstanceRegistry(home, roots, func(r *InstanceRegistry) error {
		_, _, err := r.transitionStore(stateDir, "pending", "active", revision, keyDigest)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := step("active"); err != nil {
		return nil, err
	}
	return openInstanceStore(home, stateDir, roots)
}

func getInstanceStoreRecord(home, stateDir string, roots CheckoutRoots) (registrySnapshot, instanceRecord, error) {
	var snapshot registrySnapshot
	var record instanceRecord
	err := withInstanceRegistry(home, roots, func(r *InstanceRegistry) error {
		var err error
		snapshot, record, err = r.storeRecord(stateDir)
		return err
	})
	return snapshot, record, err
}

func openInstanceStore(home, stateDir string, roots CheckoutRoots) (*Directory, error) {
	var snapshot registrySnapshot
	var record instanceRecord
	err := withInstanceRegistryMode(home, roots, false, func(r *InstanceRegistry) error {
		var err error
		snapshot, record, err = r.storeRecord(stateDir)
		return err
	})
	if err != nil {
		return nil, err
	}
	if record.StoreState == "" {
		return nil, ErrInstanceStoreUninitialized
	}
	if record.StoreState != "active" {
		return nil, ErrInstanceStoreRecoveryRequired
	}
	return openCheckedInstanceNamespace(home, stateDir, roots, snapshot, record)
}

func recoverInstanceStore(home, stateDir string, roots CheckoutRoots) (*Directory, error) {
	snapshot, record, err := getInstanceStoreRecord(home, stateDir, roots)
	if err != nil {
		return nil, err
	}
	if record.StoreState == "active" {
		return nil, ErrInstanceStoreInitialized
	}
	if record.StoreState != "pending" {
		return nil, ErrInstanceStoreUninitialized
	}
	path, identity, stateFile, err := openInstanceIdentity(stateDir)
	if err != nil {
		return nil, err
	}
	defer stateFile.Close()
	if path != record.Path || identity != record.Identity {
		return nil, ErrInstanceReplaced
	}
	dir, err := createInstanceNamespace(home, record.ID, roots, false)
	if err != nil {
		return nil, err
	}
	expected, err := json.Marshal(storeMarker{1, snapshot.RegistryID, record.ID, record.StoreRevision})
	var keyDigest string
	if err == nil {
		var raw []byte
		var exists bool
		raw, exists, err = dir.ReadEntry(instanceMarker, 1024)
		if err == nil && exists && !bytes.Equal(raw, expected) {
			err = ErrInstanceStoreRecoveryRequired
		}
		if err == nil && !exists {
			err = dir.requireOnly(".lock")
			if err == nil {
				err = verifyInstancePath(path, stateFile)
			}
			if err == nil {
				err = dir.WriteAtomic(instanceMarker, expected)
			}
		}
	}
	if err == nil {
		err = dir.confirmEntry(instanceMarker, 1024)
	}
	if err == nil {
		var key []byte
		var exists bool
		key, exists, err = dir.ReadEntry(instanceKey, 32)
		err = validateRecoveryKeyRead(key, exists, err)
		if err == nil && !exists {
			err = dir.requireOnly(".lock", instanceMarker)
			if err == nil {
				err = createInstanceKey(dir)
			}
		}
		if err == nil {
			err = dir.confirmEntry(instanceKey, 32)
		}
		if err == nil {
			keyDigest, err = instanceKeyDigest(dir)
		}
	}
	closeErr := dir.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err := verifyInstancePath(path, stateFile); err != nil {
		return nil, err
	}
	err = withInstanceRegistry(home, roots, func(r *InstanceRegistry) error {
		_, _, err := r.transitionStore(stateDir, "pending", "active", record.StoreRevision, keyDigest)
		return err
	})
	if err != nil {
		return nil, err
	}
	return openInstanceStore(home, stateDir, roots)
}

// validateRecoveryKeyRead consumes the temporary read buffer. The recovery
// path reads the key again for its digest and must not retain this copy.
func validateRecoveryKeyRead(key []byte, exists bool, readErr error) error {
	defer clear(key)
	if readErr != nil {
		return readErr
	}
	if exists && len(key) != 32 {
		return ErrInstanceStoreRecoveryRequired
	}
	return nil
}

func createInstanceNamespace(home, id string, roots CheckoutRoots, exclusive bool) (*Directory, error) {
	if !validInstanceID(id) {
		return nil, ErrRegistryCorrupt
	}
	parent, err := openProtectedDirectory(home, roots, ".agent-commander", "security", "instances")
	if err != nil {
		return nil, err
	}
	if err := parent.Close(); err != nil {
		return nil, err
	}
	path := filepath.Join(home, ".agent-commander", "security", "instances", id)
	if err := os.Mkdir(path, 0700); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if exclusive {
			return nil, ErrInstanceStoreRecoveryRequired
		}
	} else if err := syncDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	// Explicit initialization/recovery may create the namespace lock. Ordinary
	// open-existing operations require that lock to already be present.
	return openProtectedDirectoryMode(home, roots, true, ".agent-commander", "security", "instances", id)
}

func (d *Directory) requireOnly(allowed ...string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validate(); err != nil {
		return err
	}
	fd, err := unix.Openat(int(d.dirs[len(d.dirs)-1].Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), ".")
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return err
	}
	for _, name := range names {
		ok := false
		for _, value := range allowed {
			if name == value {
				ok = true
				break
			}
		}
		if !ok {
			return ErrInstanceStoreRecoveryRequired
		}
	}
	return d.validate()
}

func createInstanceKey(dir *Directory) error {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	defer func() {
		for i := range key {
			key[i] = 0
		}
	}()
	return dir.UpdateAtomic(instanceKey, 32, func(_ []byte, exists bool) ([]byte, error) {
		if exists {
			return nil, ErrInstanceStoreRecoveryRequired
		}
		return key, nil
	})
}

func instanceKeyDigest(dir *Directory) (string, error) {
	key, exists, err := dir.ReadEntry(instanceKey, 32)
	if err != nil {
		return "", err
	}
	if !exists || len(key) != 32 {
		return "", ErrInstanceStoreRecoveryRequired
	}
	digest := sha256.Sum256(key)
	for i := range key {
		key[i] = 0
	}
	return hex.EncodeToString(digest[:]), nil
}

func openInstanceNamespace(home, id string, roots CheckoutRoots) (*Directory, error) {
	if !validInstanceID(id) {
		return nil, ErrRegistryCorrupt
	}
	dir, err := openProtectedDirectoryMode(home, roots, false, ".agent-commander", "security", "instances", id)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrInstanceStoreRecoveryRequired
	}
	return dir, err
}

func openCheckedInstanceNamespace(home, stateDir string, roots CheckoutRoots, snapshot registrySnapshot, record instanceRecord) (*Directory, error) {
	path, identity, stateFile, err := openInstanceIdentity(stateDir)
	if err != nil {
		return nil, err
	}
	if path != record.Path || identity != record.Identity {
		stateFile.Close()
		return nil, ErrInstanceReplaced
	}
	dir, err := openInstanceNamespace(home, record.ID, roots)
	if err != nil {
		stateFile.Close()
		return nil, err
	}
	expected, err := json.Marshal(storeMarker{1, snapshot.RegistryID, record.ID, record.StoreRevision})
	if err != nil {
		dir.Close()
		stateFile.Close()
		return nil, err
	}
	previous := dir.guard
	dir.guard = func(d *Directory) error {
		if previous != nil {
			if err := previous(d); err != nil {
				return err
			}
		}
		if err := verifyInstancePath(path, stateFile); err != nil {
			return err
		}
		fd, err := unix.Openat(int(d.dirs[len(d.dirs)-1].Fd()), instanceMarker, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return ErrInstanceStoreRecoveryRequired
		}
		f := os.NewFile(uintptr(fd), instanceMarker)
		defer f.Close()
		if err := validateFile(f); err != nil {
			return err
		}
		if err := matchEntry(int(d.dirs[len(d.dirs)-1].Fd()), instanceMarker, f); err != nil {
			return err
		}
		raw, err := io.ReadAll(io.LimitReader(f, 1025))
		if err != nil || !bytes.Equal(raw, expected) {
			return ErrInstanceStoreRecoveryRequired
		}
		return nil
	}
	dir.extra = append(dir.extra, stateFile)
	dir.reserved = append(dir.reserved, instanceMarker)
	if err := dir.validate(); err != nil {
		dir.Close()
		return nil, err
	}
	if record.StoreState == "active" {
		digest, err := instanceKeyDigest(dir)
		if err != nil {
			dir.Close()
			return nil, err
		}
		if digest != record.KeyDigest {
			dir.Close()
			return nil, ErrInstanceStoreRecoveryRequired
		}
	}
	return dir, nil
}
