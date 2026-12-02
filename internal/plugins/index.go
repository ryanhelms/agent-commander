package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	pluginapi "agentcommander/plugin-api"
)

// MaxIndexBytes bounds the plugin index a reader accepts.
const MaxIndexBytes = 1 << 20

// ReadIndex reads and validates the index at an explicitly supplied local file
// or HTTPS URL. It does not use or update Commander state.
func ReadIndex(ctx context.Context, location string) (pluginapi.PluginIndex, error) {
	location = strings.TrimSpace(location)
	if rel, ok := strings.CutPrefix(location, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return pluginapi.PluginIndex{}, fmt.Errorf("find home directory for the plugin index: %w", err)
		}
		return readIndexFile(filepath.Join(home, rel))
	}
	if filepath.IsAbs(location) {
		return readIndexFile(location)
	}
	target, err := url.Parse(location)
	if err != nil {
		return pluginapi.PluginIndex{}, errors.New("use an HTTPS URL or an absolute path to a local plugin index")
	}
	switch target.Scheme {
	case "https":
		return readIndexWeb(ctx, indexHTTPClient(), target)
	case "http":
		return pluginapi.PluginIndex{}, errors.New("use HTTPS to read a remote plugin index")
	case "file":
		if (target.Host != "" && !strings.EqualFold(target.Host, "localhost")) || target.User != nil ||
			!filepath.IsAbs(target.Path) || target.ForceQuery || target.RawQuery != "" || target.Fragment != "" {
			return pluginapi.PluginIndex{}, errors.New("use a file:/// URL to a local plugin index")
		}
		return readIndexFile(target.Path)
	default:
		return pluginapi.PluginIndex{}, errors.New("use an HTTPS URL or an absolute path to a local plugin index")
	}
}

func readIndexFile(path string) (pluginapi.PluginIndex, error) {
	// Opening a named pipe in blocking mode could wait before Stat rejects it.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return pluginapi.PluginIndex{}, fmt.Errorf("open plugin index file: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return pluginapi.PluginIndex{}, fmt.Errorf("inspect plugin index file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return pluginapi.PluginIndex{}, errors.New("the plugin index path must name a regular file")
	}
	return readIndexBody(file, info.Size())
}

func indexHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many plugin index redirects")
			}
			if !isIndexHTTPS(next.URL) {
				return errors.New("plugin index redirects require HTTPS URLs without credentials")
			}
			next.Header.Del("Referer")
			return nil
		},
	}
}

func isIndexHTTPS(target *url.URL) bool {
	return target.Scheme == "https" && target.Hostname() != "" && target.User == nil
}

func readIndexWeb(ctx context.Context, client *http.Client, target *url.URL) (pluginapi.PluginIndex, error) {
	if !isIndexHTTPS(target) {
		return pluginapi.PluginIndex{}, errors.New("use an HTTPS URL without credentials for the plugin index")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return pluginapi.PluginIndex{}, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return pluginapi.PluginIndex{}, fmt.Errorf("fetch plugin index: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return pluginapi.PluginIndex{}, fmt.Errorf("plugin index request returned HTTP %d", res.StatusCode)
	}
	return readIndexBody(res.Body, res.ContentLength)
}

func readIndexBody(reader io.Reader, size int64) (pluginapi.PluginIndex, error) {
	if size > MaxIndexBytes {
		return pluginapi.PluginIndex{}, fmt.Errorf("the plugin index is larger than %d bytes", MaxIndexBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(reader, MaxIndexBytes+1))
	if err != nil {
		return pluginapi.PluginIndex{}, fmt.Errorf("read plugin index: %w", err)
	}
	return ParseIndex(raw)
}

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
