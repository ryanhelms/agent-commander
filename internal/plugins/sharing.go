package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// Page sharing is the owner's per-plugin choice, on this device, to let
// friends read the plugin's declarative pages through the relay. It is off
// unless the owner turns it on, and it lives in its own file beside
// installed.json, so installed.json keeps its format and an older build
// ignores it.
//
// A choice holds for the record as it was when the owner made it: the
// consent items and the publisher key. A later version that asks for more,
// or is signed by another key, reads as unshared, and the next write of
// installed.json forgets the choice, so a rollback cannot bring it back. A
// removed plugin's choice is forgotten the same way, so a reinstall starts
// unshared.
const sharingName = "page-sharing.json"

const maxSharingSize = 1 << 20

type pageShare struct {
	Consent        []ConsentItem `json:"consent"`
	KeyFingerprint string        `json:"key_fingerprint,omitempty"`
}

type sharingFile struct {
	Schema  int                  `json:"schema"`
	Plugins map[string]pageShare `json:"plugins"`
}

func sharingPath(stateDir string) string { return filepath.Join(Root(stateDir), sharingName) }

func shareOf(r Record) pageShare {
	share := pageShare{Consent: r.Consented()}
	if r.Source != nil {
		share.KeyFingerprint = r.Source.PublisherKey.Fingerprint
	}
	return share
}

func (s pageShare) holds(r Record) bool {
	now := shareOf(r)
	return s.KeyFingerprint == now.KeyFingerprint && slices.Equal(sortItems(slices.Clone(s.Consent)), now.Consent)
}

// readSharing returns the stored choices. A missing file shares nothing; a
// file that cannot be read shares nothing either.
func readSharing(stateDir string) (map[string]pageShare, error) {
	raw, err := readLimited(sharingPath(stateDir), maxSharingSize)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]pageShare{}, nil
	}
	if err != nil {
		return map[string]pageShare{}, err
	}
	var file sharingFile
	if err := json.Unmarshal(raw, &file); err != nil || file.Schema != 1 {
		return map[string]pageShare{}, fmt.Errorf("invalid %s", sharingName)
	}
	if file.Plugins == nil {
		file.Plugins = map[string]pageShare{}
	}
	return file.Plugins, nil
}

func writeSharing(stateDir string, shares map[string]pageShare) error {
	raw, err := json.MarshalIndent(sharingFile{Schema: 1, Plugins: shares}, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(sharingPath(stateDir), append(raw, '\n'))
}

// SharesPages reports whether the owner shares the record's declarative
// pages with friends: it was turned on for this record's consent and key.
func SharesPages(stateDir string, r Record) bool {
	shares, err := readSharing(stateDir)
	if err != nil {
		return false
	}
	share, ok := shares[r.ID]
	return ok && share.holds(r)
}

// SetSharePages turns page sharing on or off for an installed plugin. Only
// the owner calls it, from an owner route or agentctl.
func SetSharePages(stateDir, id string, share bool) (Record, error) {
	installed, err := List(stateDir)
	if err != nil {
		return Record{}, err
	}
	index := slices.IndexFunc(installed, func(r Record) bool { return r.ID == id })
	if index < 0 {
		return Record{}, fmt.Errorf("%w: %s", ErrNotInstalled, id)
	}
	shares, err := readSharing(stateDir)
	if err != nil && share {
		return Record{}, err
	}
	if share {
		shares[id] = shareOf(installed[index])
	} else {
		delete(shares, id)
	}
	return installed[index], writeSharing(stateDir, shares)
}

// pruneSharing forgets every choice whose plugin is gone or whose record no
// longer matches it. saveInstalled calls it after each write.
func pruneSharing(stateDir string, records []Record) error {
	shares, err := readSharing(stateDir)
	if err != nil {
		// An unreadable file shares nothing; replace it with an empty one.
		return writeSharing(stateDir, map[string]pageShare{})
	}
	kept := maps.Clone(shares)
	for id, share := range shares {
		i := slices.IndexFunc(records, func(r Record) bool { return r.ID == id })
		if i < 0 || !share.holds(records[i]) {
			delete(kept, id)
		}
	}
	if len(kept) == len(shares) {
		return nil
	}
	return writeSharing(stateDir, kept)
}
