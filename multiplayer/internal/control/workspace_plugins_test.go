package control

import (
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestWorkspacePluginRecommendations(t *testing.T) {
	s := newSocialFixture(t)
	h := s.Handler()
	call := func(user, method, path string, in any, status int) *httptest.ResponseRecorder {
		t.Helper()
		return socialRequest(t, h, user, user+"-device", method, path, in, status)
	}
	for _, user := range []string{"alice", "bob", "cara"} {
		call(user, "PUT", "/v1/profile", map[string]string{"handle": user}, 200)
		lease := shareResponse[Lease](t, call(user, "POST", "/v1/session", nil, 200))
		call(user, "PUT", "/v1/session", leaseProof{lease.Session, lease.Generation}, 200)
	}
	call("alice", "POST", "/v1/friends/bob", nil, 200)
	call("bob", "PUT", "/v1/friends/alice", nil, 200)
	group := shareResponse[struct{ ID string }](t, call("alice", "POST", "/v1/groups", map[string]string{"name": "Crew"}, 200)).ID
	call("alice", "PUT", "/v1/groups/"+group+"/members/bob", nil, 200)
	w := shareResponse[workspace](t, call("alice", "POST", "/v1/workspaces", map[string]string{"name": "Relay", "goal": "Ship", "repository": "repo", "base": "main", "group": group, "integration": "queue"}, 200))
	path := "/v1/workspaces/" + w.ID + "/plugins"

	// A new workspace recommends nothing.
	if got := shareResponse[WorkspacePlugins](t, call("bob", "GET", path, nil, 200)); got.Workspace != w.ID || got.Plugins == nil || len(got.Plugins) != 0 {
		t.Fatalf("empty list: %+v", got)
	}
	list := []WorkspacePlugin{
		{ID: "acme.jira", Repository: "acme/commander-jira", Name: "Jira", Description: "Issues for the board.",
			PublisherKeyFingerprint: "sha256:" + strings.Repeat("ab", 32)},
		{ID: "acme.lint", Repository: "acme/commander-lint", Name: "Lint"},
	}
	set := shareResponse[WorkspacePlugins](t, call("alice", "PUT", path, map[string]any{"plugins": list}, 200))
	if !reflect.DeepEqual(set.Plugins, list) {
		t.Fatalf("set = %+v", set)
	}
	// A member's device learns the list, in the owner's order.
	if got := shareResponse[WorkspacePlugins](t, call("bob", "GET", path, nil, 200)); !reflect.DeepEqual(got.Plugins, list) {
		t.Fatalf("bob reads %+v", got)
	}
	// Only the owner sets it; someone outside the group cannot see it.
	call("bob", "PUT", path, map[string]any{"plugins": []WorkspacePlugin{}}, 403)
	call("cara", "GET", path, nil, 404)
	call("cara", "PUT", path, map[string]any{"plugins": []WorkspacePlugin{}}, 404)

	// The relay refuses anything but plain, bounded entries, and changes nothing.
	for name, bad := range map[string]any{
		"no list":            map[string]any{},
		"an unknown field":   map[string]any{"plugins": []map[string]any{{"id": "acme.x", "repository": "acme/x", "name": "X", "install": true}}},
		"an undotted ID":     map[string]any{"plugins": []WorkspacePlugin{{ID: "jira", Repository: "acme/x", Name: "X"}}},
		"a tag":              map[string]any{"plugins": []WorkspacePlugin{{ID: "acme.x", Repository: "acme/x@v1", Name: "X"}}},
		"a URL":              map[string]any{"plugins": []WorkspacePlugin{{ID: "acme.x", Repository: "https://example.test/x", Name: "X"}}},
		"a two-line name":    map[string]any{"plugins": []WorkspacePlugin{{ID: "acme.x", Repository: "acme/x", Name: "X\nInstalled"}}},
		"no name":            map[string]any{"plugins": []WorkspacePlugin{{ID: "acme.x", Repository: "acme/x", Name: " "}}},
		"a bad fingerprint":  map[string]any{"plugins": []WorkspacePlugin{{ID: "acme.x", Repository: "acme/x", Name: "X", PublisherKeyFingerprint: "abc"}}},
		"a repeated plugin":  map[string]any{"plugins": []WorkspacePlugin{list[0], list[0]}},
		"a repeated source":  map[string]any{"plugins": []WorkspacePlugin{list[1], {ID: "acme.other", Repository: "ACME/commander-lint", Name: "Other"}}},
		"too many":           map[string]any{"plugins": make([]WorkspacePlugin, MaxWorkspacePlugins+1)},
		"a very long blurb":  map[string]any{"plugins": []WorkspacePlugin{{ID: "acme.x", Repository: "acme/x", Name: "X", Description: strings.Repeat("a", 1025)}}},
		"a hidden direction": map[string]any{"plugins": []WorkspacePlugin{{ID: "acme.x", Repository: "acme/x", Name: "X‮"}}},
	} {
		t.Run(name, func(t *testing.T) { call("alice", "PUT", path, bad, 400) })
	}
	if got := shareResponse[WorkspacePlugins](t, call("bob", "GET", path, nil, 200)); !reflect.DeepEqual(got.Plugins, list) {
		t.Fatalf("a refused edit changed the list: %+v", got)
	}

	// The workspace list keeps its shape; recommendations have their own route.
	raw := call("bob", "GET", "/v1/workspaces", nil, 200).Body.String()
	if strings.Contains(raw, "plugins") {
		t.Fatalf("workspace list carries recommendations: %s", raw)
	}

	// The owner clears it; a member who leaves no longer reads it.
	call("alice", "PUT", path, map[string]any{"plugins": list[:1]}, 200)
	call("bob", "DELETE", "/v1/workspaces/"+w.ID+"/membership", nil, 200)
	call("bob", "GET", path, nil, 404)
	if got := shareResponse[WorkspacePlugins](t, call("alice", "PUT", path, map[string]any{"plugins": []WorkspacePlugin{}}, 200)); len(got.Plugins) != 0 {
		t.Fatalf("cleared list: %+v", got)
	}
}
