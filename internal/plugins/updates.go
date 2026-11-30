package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Update check results. A check reads the newest release's signed statement
// and nothing else, so it stages and installs nothing.
const (
	// UpdateAvailable: the newest release is newer and signed by the pinned key.
	UpdateAvailable = "available"
	// UpdateCurrent: the newest release is the installed one, or not newer.
	UpdateCurrent = "current"
	// UpdateKeyChanged: the newest release is signed by another key, so it
	// is not offered.
	UpdateKeyChanged = "key_changed"
	// UpdateFailed: gh failed, or the release did not verify.
	UpdateFailed = "failed"
)

const (
	updatesName = ".updates.json"
	// MaxUpdateChecks bounds how many plugins one check run reads.
	MaxUpdateChecks = 64
	// UpdateCallTimeout bounds each gh call of a check when the GitHub value
	// sets no timeout of its own.
	UpdateCallTimeout = 30 * time.Second
	// UpdateRunTimeout bounds one whole check run, whoever starts it.
	UpdateRunTimeout = 2 * time.Minute
	maxUpdatesBytes  = 1 << 20
)

// UpdateCheck is the last check of one plugin installed from a release. It
// names the installed version and digest it was made against, so it stops
// applying once the plugin is updated, rolled back or removed.
type UpdateCheck struct {
	ID               string `json:"id"`
	Repository       string `json:"repository"`
	InstalledVersion string `json:"installed_version"`
	InstalledTag     string `json:"installed_tag"`
	InstalledDigest  string `json:"installed_digest"`
	Status           string `json:"status"`
	// LatestTag and LatestVersion name the newest release, when it was read.
	LatestTag     string `json:"latest_tag,omitempty"`
	LatestVersion string `json:"latest_version,omitempty"`
	// KeyFingerprint is the key that signed the newest release.
	KeyFingerprint string    `json:"key_fingerprint,omitempty"`
	Error          string    `json:"error,omitempty"`
	CheckedAt      time.Time `json:"checked_at"`
}

type updatesFile struct {
	Schema  int           `json:"schema"`
	Updates []UpdateCheck `json:"updates"`
}

func updatesPath(stateDir string) string { return filepath.Join(Root(stateDir), updatesName) }

// UpdatesPath is the file update checks write. Readers watch it for changes
// made by another process, such as agentctl.
func UpdatesPath(stateDir string) string { return updatesPath(stateDir) }

// applies reports whether the check was made against the installed record.
func (c UpdateCheck) applies(r Record) bool {
	return r.Source != nil && c.ID == r.ID && c.InstalledVersion == r.Version && c.InstalledDigest == r.Digest &&
		c.InstalledTag == r.Source.Tag && strings.EqualFold(c.Repository, r.Source.Repository)
}

// CheckUpdates reads the newest release of each plugin installed from a
// GitHub release, or only of id when it is not empty, and records the result.
// For each plugin it runs gh release view on the pinned repository and, only
// when the newest tag is not the installed one, downloads that release's
// signed statement, signature and public key (at most 73 KiB) to verify
// them. It never downloads an archive, stages or installs: the person takes
// an update through StageRelease and the existing consent rules. A plugin
// installed from a local folder is skipped. At most MaxUpdateChecks plugins
// are read per run; a plugin past the cap is reported as failed and not
// read. Each gh call has a deadline, and so does the whole run.
func CheckUpdates(ctx context.Context, stateDir, id string, gh GitHub) ([]UpdateCheck, error) {
	records, err := List(stateDir)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, UpdateRunTimeout)
	defer cancel()
	if gh.Timeout <= 0 {
		gh.Timeout = UpdateCallTimeout
	}
	var checked []UpdateCheck
	read := 0
	found := id == ""
	for _, r := range records {
		if id != "" && r.ID != id {
			continue
		}
		found = true
		if r.Source == nil {
			if id != "" {
				return nil, fmt.Errorf("plugin %s was installed from a local folder, so it has no releases to check", r.ID)
			}
			continue
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			// The caller went away; keep the results already saved.
			return nil, ctx.Err()
		}
		if read == MaxUpdateChecks || ctx.Err() != nil {
			skipped := newCheck(r)
			skipped.Error = fmt.Sprintf("not checked: one run reads at most %d plugins within %s; check this plugin by its ID", MaxUpdateChecks, UpdateRunTimeout)
			checked = append(checked, skipped)
			continue
		}
		read++
		checked = append(checked, checkOne(ctx, r, gh))
	}
	if !found {
		return nil, fmt.Errorf("%w: %s", ErrNotInstalled, id)
	}
	if err := recordUpdates(stateDir, records, checked); err != nil {
		return nil, err
	}
	if checked == nil {
		checked = []UpdateCheck{}
	}
	return checked, nil
}

func newCheck(r Record) UpdateCheck {
	return UpdateCheck{
		ID: r.ID, Repository: r.Source.Repository, InstalledVersion: r.Version, InstalledTag: r.Source.Tag,
		InstalledDigest: r.Digest, Status: UpdateFailed, CheckedAt: time.Now().UTC().Truncate(time.Second),
	}
}

func checkOne(ctx context.Context, r Record, gh GitHub) UpdateCheck {
	result := newCheck(r)
	ref, err := ParseReleaseRef(r.Source.Repository)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	release, err := gh.view(ctx, ref)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.LatestTag = release.TagName
	if release.TagName == r.Source.Tag {
		result.Status, result.LatestVersion = UpdateCurrent, r.Version
		return result
	}
	assets := map[string][]byte{}
	for _, asset := range []struct {
		name  string
		limit int64
	}{{StatementAsset, maxStatementBytes}, {SignatureAsset, maxSignatureBytes}, {PublicKeyAsset, maxPublicKeyBytes}} {
		if assets[asset.name], err = gh.small(ctx, release, ref.Repository(), asset.name, asset.limit); err != nil {
			result.Error = err.Error()
			return result
		}
	}
	signed, key, err := verifyStatement(assets[StatementAsset], assets[SignatureAsset], assets[PublicKeyAsset])
	if err != nil {
		result.Error = err.Error()
		return result
	}
	if signed.ID != r.ID || !strings.EqualFold(signed.Repository, r.Source.Repository) || signed.Tag != release.TagName {
		result.Error = fmt.Sprintf("the newest release of %s is signed for %s from %s@%s", r.Source.Repository, signed.ID, signed.Repository, signed.Tag)
		return result
	}
	result.LatestVersion, result.KeyFingerprint = signed.Version, key.Fingerprint
	switch {
	case key.Fingerprint != r.Source.PublisherKey.Fingerprint:
		result.Status = UpdateKeyChanged
		result.Error = fmt.Sprintf("the newest release is signed by %s, not the pinned key %s", key.Fingerprint, r.Source.PublisherKey.Fingerprint)
	case olderVersion(r.Version, signed.Version):
		result.Status = UpdateAvailable
	default:
		result.Status = UpdateCurrent
	}
	return result
}

// recordUpdates replaces the checked plugins' results and drops results that
// no longer apply to an installed record. Two concurrent runs race; the last
// write wins, and either result is a valid read of GitHub.
func recordUpdates(stateDir string, records []Record, checked []UpdateCheck) error {
	previous, err := readUpdates(stateDir)
	if err != nil {
		previous = nil
	}
	byID := map[string]UpdateCheck{}
	for _, c := range append(previous, checked...) {
		byID[c.ID] = c
	}
	kept := []UpdateCheck{}
	for _, r := range records {
		if c, ok := byID[r.ID]; ok && c.applies(r) {
			kept = append(kept, c)
		}
	}
	raw, err := json.MarshalIndent(updatesFile{Schema: 1, Updates: kept}, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(updatesPath(stateDir), append(raw, '\n'))
}

func readUpdates(stateDir string) ([]UpdateCheck, error) {
	raw, err := readLimited(updatesPath(stateDir), maxUpdatesBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file updatesFile
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil || file.Schema != 1 {
		return nil, fmt.Errorf("invalid %s", updatesName)
	}
	return file.Updates, nil
}

// Updates returns the last check of each installed plugin that still applies
// to the installed version, in ID order. It reads local files only and never
// runs gh.
func Updates(stateDir string) ([]UpdateCheck, error) {
	records, err := List(stateDir)
	if err != nil {
		return nil, err
	}
	saved, err := readUpdates(stateDir)
	if err != nil {
		return nil, err
	}
	current := []UpdateCheck{}
	for _, c := range saved {
		if i := slices.IndexFunc(records, func(r Record) bool { return r.ID == c.ID }); i >= 0 && c.applies(records[i]) {
			current = append(current, c)
		}
	}
	slices.SortFunc(current, func(a, b UpdateCheck) int { return strings.Compare(a.ID, b.ID) })
	return current, nil
}
