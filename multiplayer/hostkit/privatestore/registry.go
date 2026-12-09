//go:build darwin || linux

package privatestore

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

var (
	ErrRegistryUninitialized        = errors.New("security instance registry is not initialized")
	ErrRegistryInitialized          = errors.New("security instance registry is already initialized")
	ErrRegistryRecoveryRequired     = errors.New("security instance registry requires recovery")
	ErrRegistryCorrupt              = errors.New("security instance registry is corrupt")
	ErrRegistryConfirmationRequired = errors.New("security instance registry requires durability confirmation")
	ErrInstanceNotEnrolled          = errors.New("service instance is not enrolled")
	ErrInstanceRelocated            = errors.New("service instance directory was relocated")
	ErrInstanceReplaced             = errors.New("service instance directory was replaced")
	ErrInstanceIdentityUnavailable  = errors.New("service instance filesystem identity unavailable")
)

const registryLimit = 1 << 20
const registryMaxEntries = 1024

type instanceIdentity struct {
	Device           uint64 `json:"device"`
	Inode            uint64 `json:"inode"`
	BirthSeconds     int64  `json:"birth_seconds"`
	BirthNanoseconds uint32 `json:"birth_nanoseconds"`
	Generation       uint32 `json:"generation"`
}

type instanceRecord struct {
	ID            string           `json:"id"`
	Path          string           `json:"path"`
	Identity      instanceIdentity `json:"identity"`
	StoreState    string           `json:"store_state,omitempty"`
	StoreRevision string           `json:"store_revision,omitempty"`
	KeyDigest     string           `json:"key_digest,omitempty"`
}

type registryMarker struct {
	Version int    `json:"version"`
	ID      string `json:"id"`
}

type registrySnapshot struct {
	Version    int              `json:"version"`
	RegistryID string           `json:"registry_id"`
	Instances  []instanceRecord `json:"instances"`
}

// InstanceRegistry is an owner-local, exclusively held registry. Close it
// before opening a per-instance store; do not nest their locks. The checkout
// inventory must be independently available and must not call this registry.
// Local same-UID processes remain trusted; worker isolation is separate.
type InstanceRegistry struct {
	mu        sync.Mutex
	dir       *Directory
	confirmed bool
	syncEntry func(string, int64) error
}

func OpenInstanceRegistry(roots CheckoutRoots) (*InstanceRegistry, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return openInstanceRegistry(home, roots)
}

func openInstanceRegistry(home string, roots CheckoutRoots) (*InstanceRegistry, error) {
	return openInstanceRegistryMode(home, roots, true)
}

func openInstanceRegistryMode(home string, roots CheckoutRoots, create bool) (*InstanceRegistry, error) {
	dir, err := openProtectedDirectoryMode(home, roots, create, ".agent-commander", "security", "registry")
	if err != nil {
		return nil, err
	}
	return &InstanceRegistry{dir: dir, syncEntry: dir.confirmEntry}, nil
}

func (r *InstanceRegistry) Close() error {
	if r == nil {
		return errors.New("registry is closed")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dir == nil {
		return errors.New("registry is closed")
	}
	err := r.dir.Close()
	r.dir = nil
	return err
}

// Initialize explicitly initializes a new registry. It refuses to overwrite
// either existing record, including partially initialized or corrupt state.
// Total removal of both records cannot be distinguished from a first install;
// choosing to initialize is therefore an explicit trusted-owner decision.
func (r *InstanceRegistry) Initialize() error {
	if r == nil {
		return errors.New("registry is closed")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.load()
	if err == nil {
		return ErrRegistryInitialized
	}
	if !errors.Is(err, ErrRegistryUninitialized) {
		return err
	}
	id, err := newInstanceID()
	if err != nil {
		return err
	}
	marker, err := json.Marshal(registryMarker{Version: 1, ID: id})
	if err != nil {
		return err
	}
	snapshot, err := json.Marshal(registrySnapshot{Version: 1, RegistryID: id, Instances: []instanceRecord{}})
	if err != nil {
		return err
	}
	if err := r.dir.WriteAtomic("registry.marker", marker); err != nil {
		return err
	}
	if err := r.dir.WriteAtomic("instances.json", snapshot); err != nil {
		return err
	}
	r.confirmed = true
	return nil
}

// Confirm validates both records, syncs each file and the containing
// directory, then revalidates. Reopening or an uncertain write requires this
// explicit step before enrollment or resolution can succeed. This uses OS
// fsync semantics, not a guarantee against all hardware power-loss behavior.
func (r *InstanceRegistry) Confirm() error {
	if r == nil {
		return errors.New("registry is closed")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.confirmed = false
	if _, err := r.load(); err != nil {
		return err
	}
	if err := r.syncEntry("registry.marker", 1024); err != nil {
		return err
	}
	if err := r.syncEntry("instances.json", registryLimit); err != nil {
		return err
	}
	if _, err := r.load(); err != nil {
		return err
	}
	r.confirmed = true
	return nil
}

// Resolve verifies the current directory and never enrolls it. Relocation or
// replacement returns the existing ID alongside an error, for owner recovery;
// that ID does not authorize access while the error is present.
func (r *InstanceRegistry) Resolve(stateDir string) (string, error) {
	if r == nil {
		return "", errors.New("registry is closed")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	snapshot, err := r.load()
	if err != nil {
		return "", err
	}
	if !r.confirmed {
		return "", ErrRegistryConfirmationRequired
	}
	path, identity, file, err := openInstanceIdentity(stateDir)
	if err != nil {
		return "", err
	}
	defer file.Close()
	id, err := matchInstance(snapshot, path, identity)
	if checkErr := verifyInstancePath(path, file); checkErr != nil {
		return "", checkErr
	}
	return id, err
}

// Enroll explicitly assigns a random stable ID to an unknown directory. A
// moved or replaced directory is not silently rebound. An uncertain write
// requires explicit Confirm before a subsequent resolution or retry.
func (r *InstanceRegistry) Enroll(stateDir string) (string, error) {
	if r == nil {
		return "", errors.New("registry is closed")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	snapshot, err := r.load()
	if err != nil {
		return "", err
	}
	if !r.confirmed {
		return "", ErrRegistryConfirmationRequired
	}
	path, identity, file, err := openInstanceIdentity(stateDir)
	if err != nil {
		return "", err
	}
	defer file.Close()
	id, err := matchInstance(snapshot, path, identity)
	if err == nil || !errors.Is(err, ErrInstanceNotEnrolled) {
		if checkErr := verifyInstancePath(path, file); checkErr != nil {
			return "", checkErr
		}
		return id, err
	}
	id, err = newInstanceID()
	if err != nil {
		return "", err
	}
	if len(snapshot.Instances) >= registryMaxEntries {
		return "", errors.New("security instance registry is full")
	}
	alreadyEnrolled := errors.New("already enrolled during update")
	var existingID string
	err = r.dir.UpdateAtomic("instances.json", registryLimit, func(raw []byte, exists bool) ([]byte, error) {
		if !exists {
			return nil, ErrRegistryRecoveryRequired
		}
		current, err := parseSnapshot(raw, snapshot.RegistryID)
		if err != nil {
			return nil, err
		}
		if found, err := matchInstance(current, path, identity); err == nil {
			existingID = found
			return nil, alreadyEnrolled
		} else if !errors.Is(err, ErrInstanceNotEnrolled) {
			return nil, err
		}
		if len(current.Instances) >= registryMaxEntries {
			return nil, errors.New("security instance registry is full")
		}
		if err := verifyInstancePath(path, file); err != nil {
			return nil, err
		}
		current.Instances = append(current.Instances, instanceRecord{ID: id, Path: path, Identity: identity})
		return json.Marshal(current)
	})
	if errors.Is(err, alreadyEnrolled) {
		return existingID, nil
	}
	if err != nil {
		if errors.Is(err, ErrWriteUncertain) {
			r.confirmed = false
		}
		return "", err
	}
	if err := verifyInstancePath(path, file); err != nil {
		r.confirmed = false
		return "", errors.Join(ErrWriteUncertain, err)
	}
	return id, nil
}

func verifyInstancePath(path string, file *os.File) error {
	info, err := os.Stat(path)
	opened, openErr := file.Stat()
	if err != nil || openErr != nil || !os.SameFile(info, opened) {
		return ErrInstanceReplaced
	}
	return nil
}

func matchInstance(snapshot registrySnapshot, path string, identity instanceIdentity) (string, error) {
	for _, record := range snapshot.Instances {
		if record.Path == path && record.Identity != identity {
			return record.ID, ErrInstanceReplaced
		}
		if record.Identity == identity {
			if record.Path != path {
				return record.ID, ErrInstanceRelocated
			}
			return record.ID, nil
		}
	}
	return "", ErrInstanceNotEnrolled
}

func (r *InstanceRegistry) load() (registrySnapshot, error) {
	if r == nil || r.dir == nil {
		return registrySnapshot{}, errors.New("registry is closed")
	}
	markerBytes, markerExists, err := r.dir.ReadEntry("registry.marker", 1024)
	if err != nil {
		return registrySnapshot{}, err
	}
	snapshotBytes, snapshotExists, err := r.dir.ReadEntry("instances.json", registryLimit)
	if err != nil {
		return registrySnapshot{}, err
	}
	if !markerExists && !snapshotExists {
		return registrySnapshot{}, ErrRegistryUninitialized
	}
	if !markerExists || !snapshotExists {
		return registrySnapshot{}, ErrRegistryRecoveryRequired
	}
	var marker registryMarker
	if err := decodeCanonical(markerBytes, &marker); err != nil || marker.Version != 1 || !validInstanceID(marker.ID) {
		return registrySnapshot{}, ErrRegistryCorrupt
	}
	return parseSnapshot(snapshotBytes, marker.ID)
}

func parseSnapshot(raw []byte, markerID string) (registrySnapshot, error) {
	var snapshot registrySnapshot
	if err := decodeCanonical(raw, &snapshot); err != nil || snapshot.Version != 1 || snapshot.RegistryID != markerID || snapshot.Instances == nil || len(snapshot.Instances) > registryMaxEntries {
		return registrySnapshot{}, ErrRegistryCorrupt
	}
	ids, paths, identities := map[string]bool{}, map[string]bool{}, map[instanceIdentity]bool{}
	for _, record := range snapshot.Instances {
		if record.StoreState == "" && record.StoreRevision != "" || record.StoreState != "" && record.StoreState != "pending" && record.StoreState != "active" || record.StoreState != "" && !validInstanceID(record.StoreRevision) {
			return registrySnapshot{}, ErrRegistryCorrupt
		}
		if record.StoreState == "active" {
			if len(record.KeyDigest) != 64 || record.KeyDigest != strings.ToLower(record.KeyDigest) {
				return registrySnapshot{}, ErrRegistryCorrupt
			}
			if _, err := hex.DecodeString(record.KeyDigest); err != nil {
				return registrySnapshot{}, ErrRegistryCorrupt
			}
		} else if record.KeyDigest != "" {
			return registrySnapshot{}, ErrRegistryCorrupt
		}
		if !validInstanceID(record.ID) || !filepath.IsAbs(record.Path) || filepath.Clean(record.Path) != record.Path || len(record.Path) > 4096 || record.Identity.Inode == 0 || record.Identity.BirthSeconds <= 0 || record.Identity.BirthNanoseconds >= 1e9 || ids[record.ID] || paths[record.Path] || identities[record.Identity] {
			return registrySnapshot{}, ErrRegistryCorrupt
		}
		ids[record.ID], paths[record.Path], identities[record.Identity] = true, true, true
	}
	return snapshot, nil
}

// Only the canonical encoding generated here is accepted. This also rejects
// duplicate keys, unknown fields, trailing values and ambiguous JSON.
func decodeCanonical(raw []byte, value any) error {
	if err := json.Unmarshal(raw, value); err != nil {
		return err
	}
	canonical, err := json.Marshal(value)
	if err != nil || !bytes.Equal(raw, canonical) {
		return ErrRegistryCorrupt
	}
	return nil
}

func newInstanceID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func validInstanceID(id string) bool {
	if len(id) != 32 || id != strings.ToLower(id) {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func openInstanceIdentity(path string) (string, instanceIdentity, *os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", instanceIdentity{}, nil, errors.New("service state path must be absolute and clean")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", instanceIdentity{}, nil, fmt.Errorf("resolve service state: %w", err)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", instanceIdentity{}, nil, ErrInstanceIdentityUnavailable
	}
	resolved, err = canonicalDirectoryPath(resolved, info)
	if err != nil {
		return "", instanceIdentity{}, nil, err
	}
	fd, err := unix.Open(resolved, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", instanceIdentity{}, nil, err
	}
	file := os.NewFile(uintptr(fd), resolved)
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		file.Close()
		return "", instanceIdentity{}, nil, ErrInstanceReplaced
	}
	identity, err := directoryIdentity(file)
	if err != nil {
		file.Close()
		return "", instanceIdentity{}, nil, err
	}
	return resolved, identity, file, nil
}
