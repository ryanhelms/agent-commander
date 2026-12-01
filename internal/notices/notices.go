// Package notices is the notice bus's read side: it gathers the current
// notices from each source into one ordered set (notice.schema.json). Each
// source is a direct function over local state, so reading notices never
// reaches the network. A source that fails contributes a problem instead of
// its notices, and the others still appear.
package notices

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// SourcePlugins is the name of the plugin host notice source.
const SourcePlugins = "plugins"

// Problem says a source could not be read.
type Problem struct {
	Source string `json:"source"`
	Text   string `json:"text"`
}

// Set is the whole current notice set: the body of GET /v1/notices and of
// each GET /v1/notices/events frame.
type Set struct {
	Notices  []pluginapi.Notice `json:"notices"`
	Problems []Problem          `json:"problems,omitempty"`
}

// Source reads notices and identifies the local paths that can change them.
type Source struct {
	Name    string
	Read    func(stateDir string) ([]pluginapi.Notice, error)
	Watched func(stateDir string) []string
}

// Reader gathers notice sources in the order supplied by the service.
type Reader []Source

// PluginSource reads the plugin host's release and update notices.
func PluginSource() Source {
	return Source{Name: SourcePlugins, Read: pluginNotices, Watched: pluginNoticePaths}
}

// Read gathers every source's notices, ordered by source and then ID, so an
// unchanged state always gives an equal set.
func (sources Reader) Read(stateDir string) Set {
	set := Set{Notices: []pluginapi.Notice{}}
	for _, s := range sources {
		notices, err := s.Read(stateDir)
		if err != nil {
			// The error can name local paths; the log keeps it, the set does not.
			log.Printf("%s notices are unavailable: %v", s.Name, err)
			set.Problems = append(set.Problems, Problem{Source: s.Name, Text: s.Name + " notices are unavailable"})
			continue
		}
		slices.SortFunc(notices, func(a, b pluginapi.Notice) int { return strings.Compare(a.ID, b.ID) })
		set.Notices = append(set.Notices, notices...)
	}
	return set
}

func pluginNoticePaths(stateDir string) []string {
	return []string{
		filepath.Join(plugins.Root(stateDir), "installed.json"),
		plugins.UpdatesPath(stateDir),
		filepath.Join(plugins.Root(stateDir), ".releases"),
	}
}

// Stamp summarizes the watched paths' modification times and sizes. Writers
// replace these files by atomic rename, which also changes a directory's
// modification time.
func (sources Reader) Stamp(stateDir string) string {
	var b strings.Builder
	for _, source := range sources {
		for _, path := range source.Watched(stateDir) {
			info, err := os.Stat(path)
			if err != nil {
				b.WriteString("-;")
				continue
			}
			fmt.Fprintf(&b, "%d:%d;", info.ModTime().UnixNano(), info.Size())
		}
	}
	return b.String()
}

// pluginNotices are the plugin releases waiting on the person: a staged
// release to review, a newer release signed by the pinned key, and a newer
// release signed by another key, which is refused. A staged release of the
// same version replaces its update notice.
func pluginNotices(stateDir string) ([]pluginapi.Notice, error) {
	records, err := plugins.List(stateDir)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, r := range records {
		names[r.ID] = r.Name
	}
	name := func(id, fallback string) string {
		if n := strings.TrimSpace(names[id]); n != "" {
			return n
		}
		if fallback != "" {
			return fallback
		}
		return id
	}
	staged, err := plugins.Staged(stateDir)
	if err != nil {
		return nil, err
	}
	out := []pluginapi.Notice{}
	stagedVersion := map[string]string{}
	for _, view := range staged {
		stagedVersion[view.ID] = view.Version
		text := "Nothing from it has run. Review what it asks for before it installs."
		if view.InstalledVersion != "" {
			text = fmt.Sprintf("%s is installed. Nothing from the new version has run. Review what it asks for before it installs.", view.InstalledVersion)
		}
		out = append(out, pluginapi.Notice{
			ID: "plugins.staged:" + view.ID, Source: SourcePlugins, Kind: pluginapi.NoticeKindPluginReleaseStaged,
			Tone:  pluginapi.ToneFocus,
			Title: Clip(fmt.Sprintf("%s %s waits for your review", name(view.ID, view.Name), view.Version), 128),
			Text:  text,
			Subject: &pluginapi.NoticeSubject{
				Plugin: view.ID, Repository: view.Source.Repository, InstalledVersion: view.InstalledVersion,
				AvailableVersion: view.Version, Tag: view.Source.Tag, KeyFingerprint: view.Source.PublisherKey.Fingerprint,
				Digest: view.Digest,
			},
			Action: &pluginapi.NoticeAction{Kind: pluginapi.NoticeActionKindReviewStaged, Label: "Review"},
		})
	}
	checks, err := plugins.Updates(stateDir)
	if err != nil {
		return nil, err
	}
	for _, c := range checks {
		subject := &pluginapi.NoticeSubject{
			Plugin: c.ID, Repository: c.Repository, InstalledVersion: c.InstalledVersion,
			AvailableVersion: c.LatestVersion, Tag: c.LatestTag, KeyFingerprint: c.KeyFingerprint,
		}
		switch c.Status {
		case plugins.UpdateAvailable:
			if stagedVersion[c.ID] == c.LatestVersion {
				continue
			}
			out = append(out, pluginapi.Notice{
				ID: "plugins.update:" + c.ID, Source: SourcePlugins, Kind: pluginapi.NoticeKindPluginUpdateAvailable,
				Tone:    pluginapi.ToneFocus,
				Title:   Clip(fmt.Sprintf("%s %s is available", name(c.ID, ""), c.LatestVersion), 128),
				Text:    fmt.Sprintf("%s is installed. Review the update to see what it asks for before it installs.", c.InstalledVersion),
				Subject: subject,
				Action:  &pluginapi.NoticeAction{Kind: pluginapi.NoticeActionKindStageRelease, Label: "Review update"},
			})
		case plugins.UpdateKeyChanged:
			out = append(out, pluginapi.Notice{
				ID: "plugins.update:" + c.ID, Source: SourcePlugins, Kind: pluginapi.NoticeKindPluginUpdateRefused,
				Tone:  pluginapi.ToneFailure,
				Title: Clip(fmt.Sprintf("%s %s is signed by another key", name(c.ID, ""), c.LatestVersion), 128),
				Text: "The update is stopped; nothing was staged or installed. If the publisher really replaced its key, " +
					"remove the plugin and install it again to trust the new key.",
				Subject: subject,
			})
		}
	}
	return out, nil
}

// Clip shortens text to the notice schema's byte limit.
func Clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit - len("…")
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
