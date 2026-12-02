package harness

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"syscall"

	"agentcommander/internal/catalog"
)

const (
	maxSignedCatalog = 256 << 10
	maxPublisherKey  = 64 << 10
	// The envelope stores the exact signed bytes in base64.
	maxCatalogProof = (maxSignedCatalog+2)/3*4 + 1024
)

type signedCatalogSource struct {
	EntryURL     string                `json:"entry_url"`
	SignatureURL string                `json:"signature_url"`
	PublicKey    []byte                `json:"public_key"`
	Receipt      *SignedCatalogReceipt `json:"receipt,omitempty"`
}

type signedCatalogProof struct {
	Catalog   []byte `json:"catalog"`
	Signature []byte `json:"signature"`
}

// SignedCatalogReceipt identifies the exact verified document retained on disk.
type SignedCatalogReceipt struct {
	Revision           uint64 `json:"revision"`
	CatalogSHA256      string `json:"catalog_sha256"`
	PublisherKeySHA256 string `json:"publisher_key_sha256"`
}

func signedCatalogPaths(stateDir string) (source, proof, lock string) {
	dir := filepath.Join(stateDir, "catalog")
	return filepath.Join(dir, "harnesses-source.json"), filepath.Join(dir, "harnesses-verified.json"), filepath.Join(dir, "harnesses.lock")
}

// SetSignedCatalogSource pins owner-supplied HTTPS endpoints and an independently
// obtained Ed25519 public key. Reapplying the same pin is safe.
func SetSignedCatalogSource(ctx context.Context, stateDir, entryURL, signatureURL string, publicKey []byte) error {
	source := signedCatalogSource{EntryURL: entryURL, SignatureURL: signatureURL, PublicKey: publicKey}
	_, fingerprint, err := source.publisher()
	if err != nil {
		return err
	}
	path, _, lock := signedCatalogPaths(stateDir)
	unlock, err := lockSignedCatalog(ctx, lock)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := readCatalogSource(path)
	if err == nil {
		_, pinned, err := current.publisher()
		if err != nil {
			return err
		}
		if current.EntryURL != entryURL || current.SignatureURL != signatureURL || pinned != fingerprint {
			return errors.New("Harnesses catalog publisher and proof endpoints are already pinned")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeCatalogRecord(ctx, path, source)
}

// RefreshSignedCatalog verifies and retains a newer publisher revision.
func RefreshSignedCatalog(ctx context.Context, stateDir string) (SignedCatalogReceipt, error) {
	return refreshSignedCatalog(ctx, stateDir, catalog.FetchPublisherProof)
}

func refreshSignedCatalog(ctx context.Context, stateDir string, fetch func(context.Context, string, string, int64) (catalog.BinaryProof, error)) (SignedCatalogReceipt, error) {
	var empty SignedCatalogReceipt
	sourcePath, proofPath, lock := signedCatalogPaths(stateDir)
	source, err := readCatalogSource(sourcePath)
	if errors.Is(err, os.ErrNotExist) {
		return empty, errors.New("Harnesses catalog has no configured publisher")
	}
	if err != nil {
		return empty, err
	}
	key, fingerprint, err := source.publisher()
	if err != nil {
		return empty, err
	}
	fetched, err := fetch(ctx, source.EntryURL, source.SignatureURL, maxSignedCatalog)
	if err != nil {
		return empty, err
	}
	proof := signedCatalogProof{Catalog: fetched.Manifest, Signature: fetched.Signature}
	receipt, _, err := proof.verify(key, fingerprint)
	if err != nil {
		return empty, err
	}
	unlock, err := lockSignedCatalog(ctx, lock)
	if err != nil {
		return empty, err
	}
	defer unlock()
	currentSource, err := readCatalogSource(sourcePath)
	if err != nil {
		return empty, err
	}
	// Concurrent refreshes can advance the receipt without changing the pin.
	source.Receipt = currentSource.Receipt
	if !reflect.DeepEqual(source, currentSource) {
		return empty, errors.New("Harnesses catalog source changed during refresh")
	}
	floor := currentSource.Receipt
	if floor == nil {
		if _, err := os.Lstat(proofPath); !errors.Is(err, os.ErrNotExist) {
			return empty, errors.New("Harnesses catalog revision receipt is missing")
		}
	} else {
		switch {
		case !floor.valid() || floor.PublisherKeySHA256 != fingerprint:
			return empty, errors.New("Harnesses catalog revision receipt does not match the publisher pin")
		case receipt.Revision < floor.Revision:
			return empty, errors.New("Harnesses catalog revision would roll back")
		case receipt.Revision == floor.Revision:
			if receipt != *floor {
				return empty, errors.New("Harnesses catalog revision was reused for different bytes")
			}
			if current, err := readCatalogProof(proofPath); err == nil &&
				bytes.Equal(proof.Catalog, current.Catalog) && bytes.Equal(proof.Signature, current.Signature) {
				return *floor, nil
			}
		}
	}
	// Refuse unsafe files even when a valid receipt would permit recovery.
	if err := checkCatalogRegularFile(proofPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return empty, err
	}
	raw, err := json.Marshal(proof)
	if err != nil {
		return empty, err
	}
	if floor == nil || receipt != *floor {
		// Advance the floor first. A crash between the two renames can be
		// retried with these exact bytes or a newer signed revision.
		currentSource.Receipt = &receipt
		if err := writeCatalogRecord(ctx, sourcePath, currentSource); err != nil {
			return empty, err
		}
		// Once the receipt is durable, complete the local commit even when
		// the caller cancels. An I/O failure can still be retried safely.
		ctx = context.WithoutCancel(ctx)
	}
	if err := writeCatalogBytes(ctx, proofPath, raw); err != nil {
		return empty, err
	}
	return receipt, nil
}

func (s signedCatalogSource) publisher() (ed25519.PublicKey, string, error) {
	for _, address := range []string{s.EntryURL, s.SignatureURL} {
		if len(address) > 4096 {
			return nil, "", errors.New("Harnesses catalog HTTPS endpoint exceeds size limit")
		}
		if err := catalog.ValidateProofURL(address); err != nil {
			return nil, "", err
		}
	}
	if len(s.PublicKey) > maxPublisherKey {
		return nil, "", errors.New("Harnesses publisher public key exceeds size limit")
	}
	keyPEM := bytes.TrimSpace(s.PublicKey)
	if !bytes.HasPrefix(keyPEM, []byte("-----BEGIN PUBLIC KEY-----")) ||
		bytes.Count(keyPEM, []byte("-----BEGIN ")) != 1 {
		return nil, "", errors.New("expected one PEM public key")
	}
	return catalog.ParsePublisherKey(keyPEM)
}

func readCatalogSource(path string) (signedCatalogSource, error) {
	var source signedCatalogSource
	err := readCatalogRecord(path, (maxPublisherKey+2)/3*4+(64<<10), &source)
	return source, err
}

func readCatalogProof(path string) (signedCatalogProof, error) {
	var proof signedCatalogProof
	err := readCatalogRecord(path, maxCatalogProof, &proof)
	return proof, err
}

func (r SignedCatalogReceipt) valid() bool {
	return r.Revision != 0 && catalogDigest(r.CatalogSHA256) && catalogDigest(r.PublisherKeySHA256)
}

func catalogDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func readCatalogRecord(path string, limit int64, target any) error {
	if err := checkCatalogDirectories(path, false); err != nil {
		return err
	}
	file, err := openCatalogRegularFile(path, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > limit {
		return errors.New("Harnesses catalog state exceeds size limit")
	}
	return decodeStrictCatalogJSON(raw, target)
}

func writeCatalogRecord(ctx context.Context, path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return writeCatalogBytes(ctx, path, raw)
}

func writeCatalogBytes(ctx context.Context, path string, raw []byte) error {
	if err := writeAtomic(ctx, path, raw); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func checkCatalogDirectories(path string, create bool) error {
	dir := filepath.Dir(path)
	state := filepath.Dir(dir)
	if err := checkCatalogAncestors(filepath.Dir(state)); err != nil {
		return err
	}
	if create {
		if err := os.MkdirAll(state, 0700); err != nil {
			return err
		}
	}
	if err := checkCatalogDirectory(state); err != nil {
		return err
	}
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return checkCatalogDirectory(dir)
}

// Walk both the configured ancestors and their resolved targets. Sticky
// system directories such as /tmp protect names owned by this user or root.
func checkCatalogAncestors(path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	return checkCatalogAncestor(absolute, 0)
}

func checkCatalogAncestor(path string, links int) error {
	if links == 40 {
		return errors.New("too many symbolic links above Harnesses catalog state")
	}
	parent := filepath.Dir(path)
	if parent != path {
		if err := checkCatalogAncestor(parent, links); err != nil {
			return err
		}
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil // Missing ancestors are checked again after creation.
	}
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 && stat.Uid != uint32(os.Geteuid()) {
		return errors.New("Harnesses catalog state has an ancestor other users can replace")
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(parent, target)
		}
		return checkCatalogAncestor(filepath.Clean(target), links+1)
	}
	if !info.IsDir() || info.Mode().Perm()&0022 != 0 && info.Mode()&os.ModeSticky == 0 {
		return errors.New("Harnesses catalog state has an ancestor other users can replace")
	}
	return nil
}

func checkCatalogDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || !ownedCatalogPath(info) {
		return errors.New("Harnesses catalog directories must be owned by the service user and protected from other writers")
	}
	return nil
}

func ownedCatalogPath(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0022 == 0
}

func openCatalogRegularFile(path string, flags int) (*os.File, error) {
	file, err := os.OpenFile(path, flags|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !ownedCatalogPath(info) {
		file.Close()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("Harnesses catalog files must be regular, owned by the service user and protected from other writers")
	}
	return file, nil
}

func checkCatalogRegularFile(path string) error {
	file, err := openCatalogRegularFile(path, os.O_RDONLY)
	if err != nil {
		return err
	}
	return file.Close()
}

func lockSignedCatalog(ctx context.Context, path string) (func(), error) {
	if err := checkCatalogDirectories(path, true); err != nil {
		return nil, err
	}
	file, err := openCatalogRegularFile(path, os.O_CREATE|os.O_RDWR)
	if err != nil {
		return nil, err
	}
	return catalog.LockOpenFile(ctx, file)
}

func (p signedCatalogProof) verify(key ed25519.PublicKey, fingerprint string) (SignedCatalogReceipt, []Entry, error) {
	var receipt SignedCatalogReceipt
	if len(p.Catalog) > maxSignedCatalog || len(p.Signature) != ed25519.SignatureSize || !ed25519.Verify(key, p.Catalog, p.Signature) {
		return receipt, nil, errors.New("Harnesses catalog publisher signature did not verify")
	}
	file, err := decodeSignedCatalog(p.Catalog)
	if err != nil {
		return receipt, nil, err
	}
	return SignedCatalogReceipt{
		Revision: file.Revision, CatalogSHA256: fmt.Sprintf("%x", sha256.Sum256(p.Catalog)),
		PublisherKeySHA256: fingerprint,
	}, file.Harnesses, nil
}
