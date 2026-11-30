package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	pluginapi "agentcommander/plugin-api"
)

// MaxIndexBytes bounds the plugin index a reader accepts.
const MaxIndexBytes = 1 << 20

// ParseIndex reads the plugin index (plugin-index.schema.json) strictly. The
// index is untrusted data: an entry suggests a repository to install from
// and never grants trust. It refuses an index over MaxIndexBytes, one the
// schema refuses, and one that lists an ID or a repository twice.
func ParseIndex(raw []byte) (pluginapi.PluginIndex, error) {
	if len(raw) > MaxIndexBytes {
		return pluginapi.PluginIndex{}, fmt.Errorf("the plugin index is larger than %d bytes", MaxIndexBytes)
	}
	schema, err := pluginapi.Schema("plugin-index")
	if err != nil {
		return pluginapi.PluginIndex{}, err
	}
	var document any
	if err := json.Unmarshal(raw, &document); err != nil {
		return pluginapi.PluginIndex{}, fmt.Errorf("the plugin index is not JSON: %w", err)
	}
	if err := schema.Validate(document); err != nil {
		return pluginapi.PluginIndex{}, fmt.Errorf("the plugin index does not match plugin-index.schema.json: %w", err)
	}
	var index pluginapi.PluginIndex
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&index); err != nil {
		return pluginapi.PluginIndex{}, fmt.Errorf("read the plugin index: %w", err)
	}
	ids, repositories := map[string]bool{}, map[string]bool{}
	for _, entry := range index.Plugins {
		if _, err := ParseReleaseRef(entry.Repository); err != nil || strings.Contains(entry.Repository, "@") {
			return pluginapi.PluginIndex{}, fmt.Errorf("index entry %s: repository %q is not owner/repo", entry.ID, entry.Repository)
		}
		repository := strings.ToLower(entry.Repository)
		if ids[entry.ID] || repositories[repository] {
			return pluginapi.PluginIndex{}, fmt.Errorf("the plugin index lists %s or %s twice", entry.ID, entry.Repository)
		}
		ids[entry.ID], repositories[repository] = true, true
	}
	if index.Plugins == nil {
		index.Plugins = []pluginapi.PluginIndexPlugins{}
	}
	return index, nil
}

// ErrIndexMismatch reports a staged release that is not the one an index
// entry describes.
var ErrIndexMismatch = errors.New("the staged release does not match the index entry")

// CheckIndexEntry compares a staged release with the index entry it was
// staged from. The index can only refuse: a release for another plugin ID or
// repository, or one signed by a key other than the fingerprint the entry
// names. A match grants nothing; the person still consents to the key and
// the capabilities the staged view shows.
func CheckIndexEntry(entry pluginapi.PluginIndexPlugins, view StagedView) error {
	if view.ID != entry.ID || !strings.EqualFold(view.Source.Repository, entry.Repository) {
		return fmt.Errorf("%w: the index lists %s from %s, but the release is %s from %s",
			ErrIndexMismatch, entry.ID, entry.Repository, view.ID, view.Source.Repository)
	}
	if entry.PublisherKeyFingerprint != "" && NormalizeFingerprint(entry.PublisherKeyFingerprint) != view.Source.PublisherKey.Fingerprint {
		return fmt.Errorf("%w: the index expects publisher key %s, but %s %s is signed by %s",
			ErrIndexMismatch, entry.PublisherKeyFingerprint, view.ID, view.Version, view.Source.PublisherKey.Fingerprint)
	}
	return nil
}
