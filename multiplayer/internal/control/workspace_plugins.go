package control

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// MaxWorkspacePlugins bounds one workspace's recommendation list.
const MaxWorkspacePlugins = 32

// WorkspacePlugin is one plugin a workspace recommends. It is data only: it
// names a GitHub repository whose signed releases carry the plugin, and never
// installs, grants or consents to anything. A member's Commander stages the
// release and asks the member for consent, as for any other install. The
// fields are the plugin index entry's (plugin-api/plugin-index.schema.json).
type WorkspacePlugin struct {
	ID          string `json:"id"`
	Repository  string `json:"repository"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// PublisherKeyFingerprint can only refuse a release signed by another
	// key; it never stands in for the member's consent.
	PublisherKeyFingerprint string `json:"publisher_key_fingerprint,omitempty"`
}

// WorkspacePlugins is a workspace's recommendation list.
type WorkspacePlugins struct {
	Workspace string            `json:"workspace"`
	Plugins   []WorkspacePlugin `json:"plugins"`
}

// These follow the plugin index schema and internal/plugins in the Commander
// module, which this module cannot import.
var (
	pluginIDPattern   = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$`)
	fingerprintRule   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

func plainText(s string, max int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

// Check reports why an entry is not a valid recommendation, or nil.
func (p WorkspacePlugin) Check() error {
	switch {
	case len(p.ID) > 64 || !pluginIDPattern.MatchString(p.ID):
		return fmt.Errorf("invalid plugin ID %q", p.ID)
	case !repositoryPattern.MatchString(p.Repository):
		return fmt.Errorf("plugin %s: repository must be a GitHub owner/name with no tag", p.ID)
	case strings.TrimSpace(p.Name) == "" || !plainText(p.Name, 128):
		return fmt.Errorf("plugin %s: the name must be one line of plain text, at most 128 characters", p.ID)
	case !plainText(p.Description, 1024):
		return fmt.Errorf("plugin %s: the description must be plain text, at most 1024 characters", p.ID)
	case p.PublisherKeyFingerprint != "" && !fingerprintRule.MatchString(p.PublisherKeyFingerprint):
		return fmt.Errorf("plugin %s: the key fingerprint must be sha256: and 64 lowercase hex digits", p.ID)
	}
	return nil
}

// CheckWorkspacePlugins validates a whole list: at most MaxWorkspacePlugins
// valid entries, with no plugin ID or repository named twice.
func CheckWorkspacePlugins(list []WorkspacePlugin) error {
	if len(list) > MaxWorkspacePlugins {
		return fmt.Errorf("a workspace recommends at most %d plugins", MaxWorkspacePlugins)
	}
	ids, repositories := map[string]bool{}, map[string]bool{}
	for _, p := range list {
		if err := p.Check(); err != nil {
			return err
		}
		repository := strings.ToLower(p.Repository)
		if ids[p.ID] || repositories[repository] {
			return fmt.Errorf("plugin %s or repository %s is listed twice", p.ID, p.Repository)
		}
		ids[p.ID], repositories[repository] = true, true
	}
	return nil
}

func (s *Service) workspacePlugins(ctx context.Context, p Principal, r *http.Request) (any, error) {
	id := r.PathValue("id")
	visible, err := readWorkspaces(ctx, s.pool, p.User, id)
	if err != nil {
		return nil, err
	}
	if len(visible) != 1 {
		return nil, &fault{http.StatusNotFound, "no workspace " + id + " in your groups"}
	}
	list, err := readWorkspacePlugins(ctx, s.pool, id)
	return WorkspacePlugins{Workspace: id, Plugins: list}, err
}

// setWorkspacePlugins replaces the list. Only the workspace's owner may.
func (s *Service) setWorkspacePlugins(ctx context.Context, p Principal, r *http.Request) (any, error) {
	var in struct {
		Plugins []WorkspacePlugin `json:"plugins"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	if in.Plugins == nil {
		return nil, bad(`provide "plugins", an empty list to clear it`)
	}
	if err := CheckWorkspacePlugins(in.Plugins); err != nil {
		return nil, bad(err.Error())
	}
	id := r.PathValue("id")
	out := WorkspacePlugins{Workspace: id}
	err := s.writeWorkspace(ctx, p, id, func(tx pgx.Tx, _ string) error {
		var owner bool
		if err := tx.QueryRow(ctx, `SELECT owner_id=$2 FROM mp_workspaces WHERE id=$1`, id, p.User).Scan(&owner); err != nil {
			return err
		}
		if !owner {
			return &fault{http.StatusForbidden, "only the owner can recommend plugins for workspace " + id}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM mp_workspace_plugins WHERE workspace_id=$1`, id); err != nil {
			return err
		}
		for i, plugin := range in.Plugins {
			if _, err := tx.Exec(ctx, `INSERT INTO mp_workspace_plugins(workspace_id,position,plugin_id,repository,name,description,key_fingerprint)
				VALUES($1,$2,$3,$4,$5,$6,$7)`, id, i, plugin.ID, plugin.Repository, plugin.Name, plugin.Description, plugin.PublisherKeyFingerprint); err != nil {
				return err
			}
		}
		list, err := readWorkspacePlugins(ctx, tx, id)
		out.Plugins = list
		return err
	})
	return out, err
}

func readWorkspacePlugins(ctx context.Context, db workspaceReader, id string) ([]WorkspacePlugin, error) {
	rows, err := db.Query(ctx, `SELECT plugin_id,repository,name,description,key_fingerprint
		FROM mp_workspace_plugins WHERE workspace_id=$1 ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[WorkspacePlugin])
	if errors.Is(err, pgx.ErrNoRows) || list == nil {
		return []WorkspacePlugin{}, err
	}
	return list, err
}
