package device

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strings"

	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/identity"
)

// errNoRecommendations is the answer of a relay that predates workspace
// plugin recommendations. The app hides the feature on it.
var errNoRecommendations = errors.New("this relay does not keep workspace plugin recommendations; it needs an upgrade")

// workspacePlugins reads a workspace's recommended plugins, or, for
// workspace-plugins-set, replaces them as the workspace's owner. The list is
// data only: this device installs, grants and consents to nothing because of
// it. The relay's answer is untrusted, so entries that fail the relay's own
// rules, repeat an ID or repository, or exceed the limit are left out.
func (a *Agent) workspacePlugins(ctx context.Context, s identity.Session, verb string, in input) (any, error) {
	workspace, err := segment(cmp.Or(in.Workspace, in.ID))
	if err != nil {
		return nil, err
	}
	path := "/v1/workspaces/" + workspace + "/plugins"
	var answer control.WorkspacePlugins
	if verb == "workspace-plugins-set" {
		if in.Plugins == nil {
			return nil, errors.New(`provide "plugins", an empty list to clear it`)
		}
		if err := control.CheckWorkspacePlugins(*in.Plugins); err != nil {
			return nil, err
		}
		err = a.remote(ctx, s, "PUT", path, map[string]any{"plugins": *in.Plugins}, &answer)
	} else {
		err = a.remote(ctx, s, "GET", path, nil, &answer)
	}
	var status statusError
	if errors.As(err, &status) && (status.code == http.StatusMethodNotAllowed || status.code == http.StatusNotFound && status.message == "") {
		return nil, errNoRecommendations
	}
	if err != nil {
		return nil, teamRefusal(err)
	}
	return control.WorkspacePlugins{Workspace: workspace, Plugins: keepValidPlugins(answer.Plugins)}, nil
}

// keepValidPlugins is the device's filter over the relay's list.
func keepValidPlugins(list []control.WorkspacePlugin) []control.WorkspacePlugin {
	kept := []control.WorkspacePlugin{}
	ids, repositories := map[string]bool{}, map[string]bool{}
	for _, p := range list {
		repository := strings.ToLower(p.Repository)
		if len(kept) == control.MaxWorkspacePlugins || p.Check() != nil || ids[p.ID] || repositories[repository] {
			continue
		}
		ids[p.ID], repositories[repository] = true, true
		kept = append(kept, p)
	}
	return kept
}
