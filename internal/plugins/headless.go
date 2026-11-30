package plugins

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	pluginapi "agentcommander/plugin-api"
)

// HostStatementSchema is the HostStatement format this build writes and reads.
const HostStatementSchema = 1

// HostStatement travels with a plugin package from this Mac to a headless
// host. It names the exact version, the package digest and the consent the
// owner gave on the Mac. The host installs the package only when the package
// it received has that digest and asks for exactly those consent items.
type HostStatement struct {
	Schema  int    `json:"schema"`
	ID      string `json:"id"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
	// Consent is the Mac record's consent, unchanged.
	Consent Consent `json:"consent"`
	// Source is the release the Mac installed, with its pinned key. A plugin
	// the Mac installed from a local folder has none.
	Source *ReleaseSource `json:"source,omitempty"`
}

// headlessPoints are the contribution points a headless host serves.
var headlessPoints = map[string]bool{
	"tools": true, "routes": true, "events": true, "hooks.operations": true, "state.sections": true,
}

// HeadlessRefusal explains why a manifest cannot run on a headless host, or
// returns nil. A headless host loads only plugins with no UI: no UI
// capability, and contributions only to tools, routes, events, hooks and
// state sections. Plugin-defined points, extension points the plugin
// declares and harness entries are refused too.
func HeadlessRefusal(m pluginapi.ManifestV2) error {
	var refused []string
	if m.Capabilities != nil && len(m.Capabilities.UI) > 0 {
		refused = append(refused, "capabilities.ui")
	}
	if m.Contributes != nil {
		// An allow-list over the encoded keys, so a kernel point added later,
		// and every plugin-defined point, stays off the host by default.
		raw, err := json.Marshal(m.Contributes)
		var points map[string]json.RawMessage
		if err == nil {
			err = json.Unmarshal(raw, &points)
		}
		if err != nil {
			return fmt.Errorf("read the contributions of %s: %w", m.ID, err)
		}
		for point, entries := range points {
			if !headlessPoints[point] && string(entries) != "[]" && string(entries) != "null" {
				refused = append(refused, "contributes."+point)
			}
		}
	}
	if len(m.ExtensionPoints) > 0 {
		refused = append(refused, "extension_points")
	}
	if len(refused) == 0 {
		return nil
	}
	slices.Sort(refused)
	return fmt.Errorf("plugin %s has UI or contributions a headless host does not load (%s); "+
		"a headless host runs only tools, routes, events, hooks and state sections", m.ID, strings.Join(refused, ", "))
}

// ExportForHost writes the installed package of plugin id to w as a .tar.gz
// and returns the statement that goes with it. It refuses a plugin that is
// not installed, is turned off, has no recorded consent, has UI, or whose
// files no longer match the digest pinned at install. Nothing runs.
func ExportForHost(stateDir, id string, w io.Writer) (HostStatement, error) {
	record, err := installedRecord(stateDir, id)
	if err != nil {
		return HostStatement{}, err
	}
	switch {
	case record == nil:
		return HostStatement{}, fmt.Errorf("plugin %s is not installed on this Mac", id)
	case record.Disabled:
		return HostStatement{}, fmt.Errorf("plugin %s is turned off on this Mac; turn it on before deploying it", id)
	case record.Consent == nil:
		return HostStatement{}, fmt.Errorf("plugin %s has no recorded consent on this Mac; install it again here before deploying it", id)
	}
	dir := record.Dir(stateDir)
	if err := record.check(stateDir); err != nil {
		return HostStatement{}, err
	}
	manifest, err := ReadManifest(dir)
	if err != nil {
		return HostStatement{}, err
	}
	if err := HeadlessRefusal(manifest); err != nil {
		return HostStatement{}, err
	}
	consented := sortItems(append([]ConsentItem{}, record.Consent.Capabilities...))
	if asked := ManifestConsent(manifest); !slices.Equal(asked, consented) {
		return HostStatement{}, fmt.Errorf("plugin %s asks for more than was consented to on this Mac; review it here again", id)
	}
	if err := packPackage(dir, w); err != nil {
		return HostStatement{}, err
	}
	consent := *record.Consent
	consent.Capabilities = consented
	return HostStatement{Schema: HostStatementSchema, ID: record.ID, Version: record.Version,
		Digest: record.Digest, Consent: consent, Source: record.Source}, nil
}

// packPackage writes the package tree at dir as a .tar.gz the release
// unpacker accepts: directories and regular files only.
func packPackage(dir string, w io.Writer) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	err := walkPackage(dir, func(rel string, info fs.FileInfo, path string) error {
		switch mode := info.Mode(); {
		case mode.IsDir():
			return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: rel + "/", Mode: 0o700})
		case mode&fs.ModeSymlink != 0:
			return fmt.Errorf("the package holds the link %s; a headless host accepts no links", rel)
		default:
			perm := int64(0o600)
			if mode.Perm()&0o111 != 0 {
				perm = 0o700
			}
			if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: rel, Mode: perm, Size: info.Size()}); err != nil {
				return err
			}
			file, err := os.Open(path)
			if err != nil {
				return err
			}
			defer file.Close()
			written, err := io.Copy(tw, io.LimitReader(file, info.Size()+1))
			if err == nil && written != info.Size() {
				err = fmt.Errorf("%s changed while it was packed", rel)
			}
			return err
		}
	})
	return errors.Join(err, tw.Close(), gz.Close())
}

// InstallForHost installs a package a Mac deployed, on the headless host
// itself. It reads at most 1 GiB of the .tar.gz archive and installs it only
// when the statement is well formed, the package holds that plugin and
// version, has no UI, has the statement's digest, and asks for exactly the
// consent items the owner gave on the Mac. A release keeps its pinned key: a
// statement whose key differs from the host's pin is refused. Only then does
// the install probe start the plugin.
func InstallForHost(ctx context.Context, stateDir string, archive io.Reader, st HostStatement, opts InstallOptions) (Record, error) {
	if err := st.validate(); err != nil {
		return Record{}, err
	}
	root := Root(stateDir)
	if err := ensurePrivateDir(root); err != nil {
		return Record{}, err
	}
	scratch, err := os.MkdirTemp(root, ".host-")
	if err != nil {
		return Record{}, err
	}
	defer os.RemoveAll(scratch)
	const archiveName = "package.tar.gz"
	path := filepath.Join(scratch, archiveName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Record{}, err
	}
	n, err := io.Copy(file, io.LimitReader(archive, maxPackageBytes+1))
	err = errors.Join(err, file.Close())
	if err == nil && n > maxPackageBytes {
		err = errors.New("the package archive exceeds 1 GiB")
	}
	if err != nil {
		return Record{}, err
	}
	pkg := filepath.Join(scratch, stagedPackage)
	if err := os.Mkdir(pkg, 0o700); err != nil {
		return Record{}, err
	}
	if err := unpackRelease(path, archiveName, pkg, defaultUnpackLimits); err != nil {
		return Record{}, err
	}
	manifest, err := ReadManifest(pkg)
	if err != nil {
		return Record{}, err
	}
	if manifest.ID != st.ID || manifest.Version != st.Version {
		return Record{}, fmt.Errorf("the package holds %s %s, but consent was given for %s %s", manifest.ID, manifest.Version, st.ID, st.Version)
	}
	if err := HeadlessRefusal(manifest); err != nil {
		return Record{}, err
	}
	digest, err := Digest(pkg)
	if err != nil {
		return Record{}, err
	}
	if digest != st.Digest {
		return Record{}, fmt.Errorf("the package is %s, not the %s that was consented to on the Mac", digest, st.Digest)
	}
	consented := sortItems(slices.Clone(st.Consent.Capabilities))
	asked := ManifestConsent(manifest)
	if !slices.Equal(asked, consented) {
		return Record{}, fmt.Errorf("plugin %s %s asks for other consent items than the owner gave on the Mac; review it on the Mac again", st.ID, st.Version)
	}
	current, err := installedRecord(stateDir, st.ID)
	if err != nil {
		return Record{}, err
	}
	if st.Source != nil {
		if _, err := checkPin(current, st.Source.Repository, st.Source.PublisherKey); err != nil {
			return Record{}, err
		}
		source := *st.Source
		opts.source = &source
	}
	consent := st.Consent
	consent.Capabilities = consented
	opts.consent = &consent
	opts.digest = st.Digest
	return Install(ctx, stateDir, pkg, opts)
}

func (st HostStatement) validate() error {
	switch {
	case st.Schema != HostStatementSchema:
		return fmt.Errorf("this host reads plugin statement schema %d, not %d; deploy a matching release", HostStatementSchema, st.Schema)
	case !pluginID.MatchString(st.ID):
		return fmt.Errorf("invalid plugin ID %q", st.ID)
	case !versionRule.MatchString(st.Version) || reservedVersion(st.Version):
		return fmt.Errorf("invalid plugin version %q", st.Version)
	case !strings.HasPrefix(st.Digest, "sha256:") || !sha256Hex.MatchString(strings.TrimPrefix(st.Digest, "sha256:")):
		return fmt.Errorf("invalid package digest %q", st.Digest)
	case st.Consent.Capabilities == nil:
		return errors.New("the statement records no consent")
	}
	if st.Source == nil {
		if st.Consent.KeyFingerprint != "" {
			return errors.New("the statement names a publisher key but no release")
		}
		return nil
	}
	if _, err := ParseReleaseRef(st.Source.Repository); err != nil {
		return err
	}
	_, fingerprint, err := parsePublisherKey([]byte(st.Source.PublisherKey.PEM))
	if err != nil {
		return err
	}
	if fingerprint != st.Source.PublisherKey.Fingerprint || st.Consent.KeyFingerprint != fingerprint {
		return errors.New("the statement's publisher key does not match the key consent was given for")
	}
	return nil
}
