package device

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/identity"
)

func TestTrayWorkspacePluginsLearnsAndSetsTheList(t *testing.T) {
	good := control.WorkspacePlugin{ID: "acme.jira", Repository: "acme/commander-jira", Name: "Jira"}
	lint := control.WorkspacePlugin{ID: "acme.lint", Repository: "acme/commander-lint", Name: "Lint", PublisherKeyFingerprint: "sha256:" + strings.Repeat("0f", 32)}
	var mu sync.Mutex
	var puts []string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/workspaces/old/plugins":
			http.NotFound(w, r) // a relay from before recommendations
		case r.URL.Path == "/v1/workspaces/hidden/plugins":
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":"no workspace hidden in your groups"}`)
		case r.Method == "PUT" && r.URL.Path == "/v1/workspaces/w2/plugins":
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"error":"only the owner can recommend plugins for workspace w2"}`)
		case r.Method == "PUT":
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			puts = append(puts, string(raw))
			mu.Unlock()
			w.Write(raw)
		default:
			// An untrusted answer: a bad entry, a repeat and a repeated source.
			json.NewEncoder(w).Encode(map[string]any{"workspace": "spoofed", "plugins": []any{
				good,
				map[string]string{"id": "acme.evil", "repository": "https://example.test/x", "name": "Evil"},
				good,
				map[string]string{"id": "acme.copy", "repository": "ACME/commander-jira", "name": "Copy"},
				map[string]string{"id": "acme.two", "repository": "acme/two", "name": "Two\nlines"},
				lint,
			}})
		}
	}))
	t.Cleanup(relay.Close)
	s := identity.Session{User: "alice", ExpiresAt: time.Now().Add(time.Hour)}
	a := &Agent{cfg: Config{Relay: relay.URL}, http: relay.Client(), creds: credentials{Session: s}}
	h := a.Handler()

	data, why := call(t, h, "workspace-plugins", input{Workspace: "w1"})
	var got control.WorkspacePlugins
	if why != "" || json.Unmarshal(data, &got) != nil {
		t.Fatalf("read: %s (%s)", data, why)
	}
	if want := (control.WorkspacePlugins{Workspace: "w1", Plugins: []control.WorkspacePlugin{good, lint}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("learned %+v, want %+v", got, want)
	}
	if !readOnlyVerbs["workspace-plugins"] || readOnlyVerbs["workspace-plugins-set"] {
		t.Error("only the read is read-only")
	}

	list := []control.WorkspacePlugin{lint}
	if _, why := call(t, h, "workspace-plugins-set", input{Workspace: "w1", Plugins: &list}); why != "" {
		t.Fatalf("set: %s", why)
	}
	empty := []control.WorkspacePlugin{}
	if _, why := call(t, h, "workspace-plugins-set", input{ID: "w1", Plugins: &empty}); why != "" {
		t.Fatalf("clear: %s", why)
	}
	bad := []control.WorkspacePlugin{{ID: "acme.x", Repository: "acme/x@v1", Name: "X"}}
	for name, in := range map[string]input{
		"no list":      {Workspace: "w1"},
		"a bad entry":  {Workspace: "w1", Plugins: &bad},
		"a path":       {Workspace: "w1/claims", Plugins: &empty},
		"no workspace": {Plugins: &empty},
	} {
		if _, why := call(t, h, "workspace-plugins-set", in); why == "" {
			t.Errorf("%s: accepted", name)
		}
	}
	mu.Lock()
	if len(puts) != 2 || !strings.Contains(puts[0], `"acme.lint"`) || puts[1] != `{"plugins":[]}` {
		t.Errorf("the relay received %q", puts)
	}
	mu.Unlock()

	if _, why := call(t, h, "workspace-plugins-set", input{Workspace: "w2", Plugins: &empty}); why != "only the owner can recommend plugins for workspace w2" {
		t.Errorf("member set: %q", why)
	}
	if _, why := call(t, h, "workspace-plugins", input{Workspace: "hidden"}); why != "no workspace hidden in your groups" {
		t.Errorf("hidden: %q", why)
	}
	if _, why := call(t, h, "workspace-plugins", input{Workspace: "old"}); why != errNoRecommendations.Error() {
		t.Errorf("older relay: %q", why)
	}
}
