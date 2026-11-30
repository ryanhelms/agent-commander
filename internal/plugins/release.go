package plugins

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The assets every plugin release carries beside its archives.
const (
	StatementAsset = "plugin-release.json"
	SignatureAsset = "plugin-release.json.sig"
	PublicKeyAsset = "publisher.pem"

	// PlatformAny is the archive for every platform, such as a theme or a
	// Node plugin.
	PlatformAny = "any"

	maxStatementBytes = 64 << 10
	maxSignatureBytes = 1 << 10
	maxPublicKeyBytes = 8 << 10
	maxArchiveBytes   = 256 << 20

	releasesDirName = ".releases"
	stagedName      = "staged.json"
	stagedPackage   = "pkg"
)

// KeyStatus says whether a staged release's publisher key is already trusted.
const (
	KeyNew    = "new"
	KeyPinned = "pinned"
)

var (
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
	platforms = []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", PlatformAny}
)

// ErrNotStaged reports a consent or discard with no staged release.
var ErrNotStaged = errors.New("no release is staged for this plugin")

// ReleaseStatement is plugin-release.json: what the publisher signs. It binds
// the repository, the tag, the plugin and every archive's digest.
type ReleaseStatement struct {
	Schema     int            `json:"schema"`
	Repository string         `json:"repository"`
	Tag        string         `json:"tag"`
	ID         string         `json:"id"`
	Version    string         `json:"version"`
	Assets     []ReleaseAsset `json:"assets"`
}

// ReleaseAsset is one platform's archive in a release statement.
type ReleaseAsset struct {
	Platform string `json:"platform"`
	Name     string `json:"name"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
}

// PublisherKey is an ed25519 publisher key and its fingerprint: "sha256:"
// and the hex SHA-256 of the key's DER bytes, as internal/catalog prints it.
type PublisherKey struct {
	Fingerprint string `json:"fingerprint"`
	PEM         string `json:"pem"`
}

// ReleaseSource records where an installed or staged version came from. Its
// key is the pin: an update must be signed by the same key.
type ReleaseSource struct {
	Repository      string       `json:"repository"`
	Tag             string       `json:"tag"`
	Asset           string       `json:"asset"`
	AssetSHA256     string       `json:"asset_sha256"`
	StatementSHA256 string       `json:"statement_sha256"`
	PublisherKey    PublisherKey `json:"publisher_key"`
}

// StagedRelease is a downloaded, verified and unpacked release waiting for
// consent. Nothing in it has run.
type StagedRelease struct {
	ID           string        `json:"id"`
	Version      string        `json:"version"`
	Name         string        `json:"name"`
	Description  string        `json:"description,omitempty"`
	Source       ReleaseSource `json:"source"`
	Digest       string        `json:"digest"`
	StagedAt     time.Time     `json:"staged_at"`
	Capabilities []ConsentItem `json:"capabilities"`
}

// StagedView is a staged release as the consent step shows it, compared with
// what is installed now.
type StagedView struct {
	StagedRelease
	// KeyStatus is "new" when no key is pinned for the plugin yet, and
	// "pinned" when the staged key is the pinned one.
	KeyStatus string `json:"key_status"`
	// NewCapabilities lists what the installed version was not consented
	// for; on a first install it is every capability.
	NewCapabilities []ConsentItem `json:"new_capabilities"`
	// InstalledVersion is the version installed now, or empty.
	InstalledVersion string `json:"installed_version,omitempty"`
	// ConsentRequired is true when the key is new or a capability was added.
	ConsentRequired bool `json:"consent_required"`
}

// ReleaseOptions adjusts a release install.
type ReleaseOptions struct {
	InstallOptions
	GitHub GitHub
	// Platform overrides this host's platform; tests set it.
	Platform string
	limits   unpackLimits
}

func (o ReleaseOptions) platform() string {
	if o.Platform != "" {
		return o.Platform
	}
	return runtime.GOOS + "-" + runtime.GOARCH
}

func releasesRoot(stateDir string) string { return filepath.Join(Root(stateDir), releasesDirName) }

func stagedDir(stateDir, id string) (string, error) {
	if len(id) > 64 || !pluginID.MatchString(id) {
		return "", fmt.Errorf("plugin id %q is invalid", id)
	}
	return filepath.Join(releasesRoot(stateDir), id), nil
}

// NormalizeFingerprint accepts a fingerprint with or without "sha256:" and
// with or without colons, in either case.
func NormalizeFingerprint(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "sha256:")
	return "sha256:" + strings.ReplaceAll(s, ":", "")
}

func parsePublisherKey(data []byte) (ed25519.PublicKey, string, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" || strings.TrimSpace(string(rest)) != "" {
		return nil, "", errors.New("publisher.pem must hold one PEM public key")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	key, ok := parsed.(ed25519.PublicKey)
	if err != nil || !ok {
		return nil, "", errors.New("publisher.pem must hold an Ed25519 public key")
	}
	sum := sha256.Sum256(block.Bytes)
	return key, "sha256:" + hex.EncodeToString(sum[:]), nil
}

// decodeSignature accepts the raw 64 signature bytes or their base64 text.
func decodeSignature(raw []byte) ([]byte, error) {
	if len(raw) == ed25519.SignatureSize {
		return raw, nil
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(decoded) != ed25519.SignatureSize {
		return nil, errors.New("plugin-release.json.sig must be a 64-byte Ed25519 signature, raw or base64")
	}
	return decoded, nil
}

// verifyStatement checks the signature over the exact statement bytes, then
// reads the statement strictly.
func verifyStatement(statement, signature, publicKey []byte) (ReleaseStatement, PublisherKey, error) {
	key, fingerprint, err := parsePublisherKey(publicKey)
	if err != nil {
		return ReleaseStatement{}, PublisherKey{}, err
	}
	sig, err := decodeSignature(signature)
	if err != nil {
		return ReleaseStatement{}, PublisherKey{}, err
	}
	if !ed25519.Verify(key, statement, sig) {
		return ReleaseStatement{}, PublisherKey{}, errors.New("the publisher signature over plugin-release.json does not verify")
	}
	var s ReleaseStatement
	decoder := json.NewDecoder(bytes.NewReader(statement))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&s); err != nil {
		return ReleaseStatement{}, PublisherKey{}, fmt.Errorf("invalid plugin-release.json: %w", err)
	}
	if decoder.More() {
		return ReleaseStatement{}, PublisherKey{}, errors.New("unexpected data after plugin-release.json")
	}
	if err := s.validate(); err != nil {
		return ReleaseStatement{}, PublisherKey{}, fmt.Errorf("invalid plugin-release.json: %w", err)
	}
	return s, PublisherKey{Fingerprint: fingerprint, PEM: string(publicKey)}, nil
}

func (s ReleaseStatement) validate() error {
	if s.Schema != 1 {
		return errors.New("schema must be 1")
	}
	if _, err := ParseReleaseRef(s.Repository + "@" + s.Tag); err != nil || s.Tag == "" {
		return errors.New("repository must be owner/repo and tag a release tag")
	}
	if len(s.ID) > 64 || !pluginID.MatchString(s.ID) || !versionRule.MatchString(s.Version) || reservedVersion(s.Version) {
		return errors.New("id or version is invalid")
	}
	if len(s.Assets) == 0 {
		return errors.New("assets is empty")
	}
	seen := map[string]bool{}
	for _, a := range s.Assets {
		if !slices.Contains(platforms, a.Platform) || seen[a.Platform] {
			return fmt.Errorf("asset platform %q is unknown or repeated; use one of %s", a.Platform, strings.Join(platforms, ", "))
		}
		if !assetName.MatchString(a.Name) || slices.Contains([]string{StatementAsset, SignatureAsset, PublicKeyAsset}, a.Name) {
			return fmt.Errorf("asset name %q is invalid", a.Name)
		}
		if !sha256Hex.MatchString(a.SHA256) || a.Size <= 0 || a.Size > maxArchiveBytes {
			return fmt.Errorf("asset %s needs a lowercase hex sha256 and a size of at most 256 MiB", a.Name)
		}
		seen[a.Platform] = true
	}
	return nil
}

func findAsset(release githubRelease, name string) (githubAsset, bool) {
	for _, a := range release.Assets {
		if a.Name == name && assetName.MatchString(a.Name) {
			return a, true
		}
	}
	return githubAsset{}, false
}

func (g GitHub) small(ctx context.Context, release githubRelease, repository, name string, limit int64) ([]byte, error) {
	asset, ok := findAsset(release, name)
	if !ok {
		return nil, fmt.Errorf("release %s has no %s; Commander installs only releases signed by their publisher", release.TagName, name)
	}
	if asset.Size > limit {
		return nil, fmt.Errorf("release asset %s exceeds %d bytes", name, limit)
	}
	var out bytes.Buffer
	if err := g.download(ctx, repository, release.TagName, name, limit, &out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// installedRecord returns the installed record of id, if any.
func installedRecord(stateDir, id string) (*Record, error) {
	installed, err := List(stateDir)
	if err != nil {
		return nil, err
	}
	for _, r := range installed {
		if r.ID == id {
			return &r, nil
		}
	}
	return nil, nil
}

// checkPin refuses a release whose repository or key differs from the one
// pinned for the installed plugin.
func checkPin(current *Record, repository string, key PublisherKey) (string, error) {
	if current == nil || current.Source == nil {
		return KeyNew, nil
	}
	if !strings.EqualFold(current.Source.Repository, repository) {
		return "", fmt.Errorf("plugin %s is installed from %s, not %s; remove it before installing it from another repository",
			current.ID, current.Source.Repository, repository)
	}
	if current.Source.PublisherKey.Fingerprint != key.Fingerprint {
		return "", fmt.Errorf("the publisher key of %s changed from %s to %s; the update is stopped and nothing was staged. "+
			"If the publisher really replaced its key, remove the plugin and install it again to trust the new key",
			current.ID, current.Source.PublisherKey.Fingerprint, key.Fingerprint)
	}
	return KeyPinned, nil
}

// StageRelease downloads a release through gh and verifies it before it
// unpacks anything: the publisher signature over plugin-release.json, the
// pinned key and repository of an installed plugin, then the archive's
// SHA-256. It unpacks the archive into a staging area and reads its manifest.
// Nothing in the package runs. A changed or missing key stages nothing.
func StageRelease(ctx context.Context, stateDir string, ref ReleaseRef, opts ReleaseOptions) (StagedView, error) {
	gh := opts.GitHub
	release, err := gh.view(ctx, ref)
	if err != nil {
		return StagedView{}, err
	}
	repository := ref.Repository()
	statement, err := gh.small(ctx, release, repository, StatementAsset, maxStatementBytes)
	if err != nil {
		return StagedView{}, err
	}
	signature, err := gh.small(ctx, release, repository, SignatureAsset, maxSignatureBytes)
	if err != nil {
		return StagedView{}, err
	}
	publicKey, err := gh.small(ctx, release, repository, PublicKeyAsset, maxPublicKeyBytes)
	if err != nil {
		return StagedView{}, err
	}
	signed, key, err := verifyStatement(statement, signature, publicKey)
	if err != nil {
		return StagedView{}, err
	}
	if !strings.EqualFold(signed.Repository, repository) || signed.Tag != release.TagName {
		return StagedView{}, fmt.Errorf("plugin-release.json is signed for %s@%s, not %s@%s", signed.Repository, signed.Tag, repository, release.TagName)
	}
	current, err := installedRecord(stateDir, signed.ID)
	if err != nil {
		return StagedView{}, err
	}
	if _, err := checkPin(current, repository, key); err != nil {
		return StagedView{}, err
	}

	platform := opts.platform()
	index := slices.IndexFunc(signed.Assets, func(a ReleaseAsset) bool { return a.Platform == platform })
	if index < 0 {
		index = slices.IndexFunc(signed.Assets, func(a ReleaseAsset) bool { return a.Platform == PlatformAny })
	}
	if index < 0 {
		return StagedView{}, fmt.Errorf("release %s has no archive for %s or for any platform", release.TagName, platform)
	}
	chosen := signed.Assets[index]
	if listed, ok := findAsset(release, chosen.Name); !ok || listed.Size != chosen.Size {
		return StagedView{}, fmt.Errorf("release %s does not carry %s at the signed size", release.TagName, chosen.Name)
	}

	root := releasesRoot(stateDir)
	if err := ensurePrivateDir(root); err != nil {
		return StagedView{}, err
	}
	scratch, err := os.MkdirTemp(root, ".incoming-")
	if err != nil {
		return StagedView{}, err
	}
	defer os.RemoveAll(scratch)
	archive := filepath.Join(scratch, chosen.Name)
	if err := downloadVerified(ctx, gh, repository, release.TagName, chosen, archive); err != nil {
		return StagedView{}, err
	}
	pkg := filepath.Join(scratch, stagedPackage)
	if err := os.Mkdir(pkg, 0o700); err != nil {
		return StagedView{}, err
	}
	limits := opts.limits
	if limits == (unpackLimits{}) {
		limits = defaultUnpackLimits
	}
	if err := unpackRelease(archive, chosen.Name, pkg, limits); err != nil {
		return StagedView{}, err
	}
	if err := os.Remove(archive); err != nil {
		return StagedView{}, err
	}
	manifest, err := ReadManifest(pkg)
	if err != nil {
		return StagedView{}, err
	}
	if manifest.ID != signed.ID || manifest.Version != signed.Version {
		return StagedView{}, fmt.Errorf("the archive holds %s %s, but the release is signed for %s %s",
			manifest.ID, manifest.Version, signed.ID, signed.Version)
	}
	// The static checks need no process, so a bad package fails here.
	for _, file := range packageFiles(manifest) {
		if info, err := os.Lstat(filepath.Join(pkg, filepath.FromSlash(file))); err != nil || !info.Mode().IsRegular() {
			return StagedView{}, fmt.Errorf("%s names %s, which is not a file in the package", ManifestName, file)
		}
	}
	if err := checkAppearance(manifest, pkg); err != nil {
		return StagedView{}, err
	}
	if err := checkStaticPages(manifest, pkg); err != nil {
		return StagedView{}, err
	}
	digest, err := Digest(pkg)
	if err != nil {
		return StagedView{}, err
	}
	statementSum := sha256.Sum256(statement)
	staged := StagedRelease{
		ID: manifest.ID, Version: manifest.Version, Name: manifest.Name, Description: manifest.Description,
		Source: ReleaseSource{
			Repository: repository, Tag: release.TagName, Asset: chosen.Name, AssetSHA256: chosen.SHA256,
			StatementSHA256: hex.EncodeToString(statementSum[:]), PublisherKey: key,
		},
		Digest: digest, StagedAt: time.Now().UTC().Truncate(time.Second), Capabilities: ManifestConsent(manifest),
	}
	raw, err := json.MarshalIndent(staged, "", "  ")
	if err != nil {
		return StagedView{}, err
	}
	for name, body := range map[string][]byte{
		stagedName: append(raw, '\n'), StatementAsset: statement, SignatureAsset: signature, PublicKeyAsset: publicKey,
	} {
		if err := os.WriteFile(filepath.Join(scratch, name), body, 0o600); err != nil {
			return StagedView{}, err
		}
	}
	dest, err := stagedDir(stateDir, staged.ID)
	if err != nil {
		return StagedView{}, err
	}
	if err := os.RemoveAll(dest); err != nil {
		return StagedView{}, err
	}
	if err := os.Rename(scratch, dest); err != nil {
		return StagedView{}, err
	}
	return stagedView(staged, current), nil
}

// downloadVerified streams the archive to path and refuses it unless its
// size and SHA-256 match the signed statement.
func downloadVerified(ctx context.Context, gh GitHub, repository, tag string, asset ReleaseAsset, path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	counter := &countingWriter{}
	err = gh.download(ctx, repository, tag, asset.Name, asset.Size, io.MultiWriter(file, hash, counter))
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if counter.n != asset.Size {
		return fmt.Errorf("%s is %d bytes, but the release is signed for %d", asset.Name, counter.n, asset.Size)
	}
	if actual := hex.EncodeToString(hash.Sum(nil)); actual != asset.SHA256 {
		return fmt.Errorf("%s has SHA-256 %s, but the release is signed for %s", asset.Name, actual, asset.SHA256)
	}
	return nil
}

type countingWriter struct{ n int64 }

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

func stagedView(staged StagedRelease, current *Record) StagedView {
	view := StagedView{StagedRelease: staged, KeyStatus: KeyNew, NewCapabilities: staged.Capabilities}
	if current != nil {
		view.InstalledVersion = current.Version
		view.NewCapabilities = addedItems(current.Consented(), staged.Capabilities)
		if current.Source != nil && current.Source.PublisherKey.Fingerprint == staged.Source.PublisherKey.Fingerprint &&
			strings.EqualFold(current.Source.Repository, staged.Source.Repository) {
			view.KeyStatus = KeyPinned
		}
	}
	// An older version asks too: a release can be withdrawn so that "latest"
	// points back at one signed by the same key.
	older := current != nil && olderVersion(staged.Version, current.Version)
	view.ConsentRequired = view.KeyStatus == KeyNew || len(view.NewCapabilities) > 0 || older
	return view
}

// olderVersion reports whether version a comes before b: dotted numbers
// compare as numbers, other parts as text, and a pre-release ("-rc1") comes
// before its release. Build metadata is ignored.
func olderVersion(a, b string) bool {
	split := func(v string) ([]string, string) {
		v, _, _ = strings.Cut(v, "+")
		core, pre, _ := strings.Cut(v, "-")
		return strings.Split(core, "."), pre
	}
	compare := func(x, y string) int {
		n, errX := strconv.ParseUint(x, 10, 64)
		m, errY := strconv.ParseUint(y, 10, 64)
		if errX == nil && errY == nil {
			return cmp.Compare(n, m)
		}
		return strings.Compare(x, y)
	}
	coreA, preA := split(a)
	coreB, preB := split(b)
	if c := slices.CompareFunc(coreA, coreB, compare); c != 0 {
		return c < 0
	}
	if preA == "" || preB == "" {
		return preA != "" && preB == ""
	}
	return slices.CompareFunc(strings.Split(preA, "."), strings.Split(preB, "."), compare) < 0
}

// readStaged reads and re-verifies one staged release: the signature, the
// statement digest and the key recorded at staging.
func readStaged(stateDir, id string) (StagedRelease, string, error) {
	dir, err := stagedDir(stateDir, id)
	if err != nil {
		return StagedRelease{}, "", err
	}
	raw, err := readLimited(filepath.Join(dir, stagedName), maxStatementBytes)
	if errors.Is(err, os.ErrNotExist) {
		return StagedRelease{}, "", fmt.Errorf("%w: %s", ErrNotStaged, id)
	}
	if err != nil {
		return StagedRelease{}, "", err
	}
	var staged StagedRelease
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&staged); err != nil || staged.ID != id {
		return StagedRelease{}, "", fmt.Errorf("staged release of %s is unreadable; discard it and install again", id)
	}
	files := map[string][]byte{}
	for name, limit := range map[string]int64{StatementAsset: maxStatementBytes, SignatureAsset: maxSignatureBytes, PublicKeyAsset: maxPublicKeyBytes} {
		if files[name], err = readLimited(filepath.Join(dir, name), limit); err != nil {
			return StagedRelease{}, "", err
		}
	}
	signed, key, err := verifyStatement(files[StatementAsset], files[SignatureAsset], files[PublicKeyAsset])
	sum := sha256.Sum256(files[StatementAsset])
	if err != nil || key.Fingerprint != staged.Source.PublisherKey.Fingerprint || hex.EncodeToString(sum[:]) != staged.Source.StatementSHA256 ||
		signed.ID != staged.ID || signed.Version != staged.Version {
		return StagedRelease{}, "", fmt.Errorf("staged release of %s no longer matches its signature; discard it and install again", id)
	}
	return staged, filepath.Join(dir, stagedPackage), nil
}

// Staged lists every staged release, compared with what is installed now.
// A staged release that no longer verifies is left out.
func Staged(stateDir string) ([]StagedView, error) {
	entries, err := os.ReadDir(releasesRoot(stateDir))
	if errors.Is(err, os.ErrNotExist) {
		return []StagedView{}, nil
	}
	if err != nil {
		return nil, err
	}
	installed, err := List(stateDir)
	if err != nil {
		return nil, err
	}
	views := []StagedView{}
	for _, entry := range entries {
		if !entry.IsDir() || !pluginID.MatchString(entry.Name()) {
			continue
		}
		staged, _, err := readStaged(stateDir, entry.Name())
		if err != nil {
			continue
		}
		var current *Record
		if i := slices.IndexFunc(installed, func(r Record) bool { return r.ID == staged.ID }); i >= 0 {
			current = &installed[i]
		}
		views = append(views, stagedView(staged, current))
	}
	return views, nil
}

// StagedOne returns the staged release of id.
func StagedOne(stateDir, id string) (StagedView, error) {
	staged, _, err := readStaged(stateDir, id)
	if err != nil {
		return StagedView{}, err
	}
	current, err := installedRecord(stateDir, id)
	if err != nil {
		return StagedView{}, err
	}
	return stagedView(staged, current), nil
}

// ConsentRequest is the person's consent to one staged release. The key
// fingerprint must be the one they were shown; a non-empty digest must be
// the staged package's, so consent applies only to what was shown.
type ConsentRequest struct {
	KeyFingerprint string `json:"key_fingerprint"`
	Digest         string `json:"digest,omitempty"`
}

// ConsentRelease records the person's consent to a staged release, pins its
// publisher key and installs it. Only now does the plugin run: the install
// probe starts it once to read its tools.
func ConsentRelease(ctx context.Context, stateDir, id string, consent ConsentRequest, opts InstallOptions) (Record, error) {
	staged, pkg, err := readStaged(stateDir, id)
	if err != nil {
		return Record{}, err
	}
	if consent.KeyFingerprint == "" || NormalizeFingerprint(consent.KeyFingerprint) != staged.Source.PublisherKey.Fingerprint {
		return Record{}, fmt.Errorf("consent names key %q, but %s %s is signed by %s",
			consent.KeyFingerprint, staged.ID, staged.Version, staged.Source.PublisherKey.Fingerprint)
	}
	if consent.Digest != "" && consent.Digest != staged.Digest {
		return Record{}, fmt.Errorf("consent names package %s, but the staged package of %s is %s; review it again", consent.Digest, id, staged.Digest)
	}
	current, err := installedRecord(stateDir, id)
	if err != nil {
		return Record{}, err
	}
	if _, err := checkPin(current, staged.Source.Repository, staged.Source.PublisherKey); err != nil {
		return Record{}, err
	}
	source := staged.Source
	opts.source = &source
	opts.digest = staged.Digest
	opts.consent = &Consent{
		Capabilities: staged.Capabilities, KeyFingerprint: staged.Source.PublisherKey.Fingerprint,
		At: time.Now().UTC().Truncate(time.Second),
	}
	record, err := Install(ctx, stateDir, pkg, opts)
	if err != nil {
		return Record{}, err
	}
	dir, _ := stagedDir(stateDir, id)
	return record, os.RemoveAll(dir)
}

// InstallRelease stages a release and installs it at once when nothing needs
// new consent: an update signed by the pinned key that adds no capability.
// Otherwise the release stays staged, and the view says what needs consent.
func InstallRelease(ctx context.Context, stateDir string, ref ReleaseRef, opts ReleaseOptions) (StagedView, *Record, error) {
	view, err := StageRelease(ctx, stateDir, ref, opts)
	if err != nil || view.ConsentRequired {
		return view, nil, err
	}
	record, err := ConsentRelease(ctx, stateDir, view.ID, ConsentRequest{
		KeyFingerprint: view.Source.PublisherKey.Fingerprint, Digest: view.Digest,
	}, opts.InstallOptions)
	if err != nil {
		return view, nil, err
	}
	return view, &record, nil
}

// DiscardStaged deletes a staged release.
func DiscardStaged(stateDir, id string) error {
	dir, err := stagedDir(stateDir, id)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrNotStaged, id)
	}
	return os.RemoveAll(dir)
}
