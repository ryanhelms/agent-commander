package service

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"agentcommander/internal/contributions"
	"agentcommander/internal/linear"
	"agentcommander/internal/plugins"
)

// The plan's acceptance check for item 6.14: Linear is re-expressed as a task
// integration. The service publishes it with no plugin installed, and it
// names the compiled tool that a plugin release may not claim.
func TestLinearIsATaskIntegration(t *testing.T) {
	f := newFixture(t)
	snapshot := decodeSnapshot(t, f.call(http.MethodGet, "/v1/plugins/contributions", "", nil, http.StatusOK, ""))
	tasks, problems := plugins.TaskIntegrations(snapshot)
	if len(problems) != 0 || len(tasks) != 1 {
		t.Fatalf("task integrations %+v, problems %v", tasks, problems)
	}
	got := tasks[0]
	if got.Owner != linear.PluginID || !got.System || got.Entry.ID != linear.PluginID || got.Entry.Name != "Linear" ||
		got.Entry.Tools.ReadIssue != linear.IssueReadID || !slices.Contains(compiledToolIDs(), got.Entry.Tools.ReadIssue) {
		t.Fatalf("Linear entry %+v", got)
	}
	vcs, problems := plugins.VCSIntegrations(snapshot)
	if len(problems) != 0 || len(vcs) != 1 || vcs[0].Owner != agentsPluginID || vcs[0].Entry.Name != "Git" {
		t.Fatalf("version control integrations %+v, problems %v", vcs, problems)
	}
	// The entry carries no credential, so no grant setting or key file name
	// reaches the snapshot that plugins and the app read.
	for _, c := range snapshot.Contributions {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(c.Value, &fields); err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"credential", "team_ids", "token", "key"} {
			if _, held := fields[secret]; held {
				t.Fatalf("%s entry of %s carries %q", c.Point, c.Owner, secret)
			}
		}
	}
}

// A third-party plugin contributes to the three points from its manifest,
// with no change to the manifest schema, and the readers keep only what its
// namespace allows.
func TestThirdPartyIntegrationsAndPacksArePublished(t *testing.T) {
	dir := t.TempDir()
	installManifest(t, dir, `{"schema":2,"id":"acme.hg","version":"1.0.0","api":"1","name":"Mercurial",
"contributes":{"integrations.vcs":[{"id":"acme.hg","name":"Mercurial","markers":[".hg"]},{"id":"commander.agents.git","name":"Not Git"}],
"agent.packs":[{"id":"acme.hg.review","name":"Review","items":[{"kind":"prompt","id":"review","name":"Review a change","file":"packs/review.md"}]}]}}`)
	snapshot := testPluginRoutes(t, dir).contributions.Snapshot()
	vcs, problems := plugins.VCSIntegrations(snapshot)
	var ids []string
	for _, v := range vcs {
		ids = append(ids, v.Entry.ID)
	}
	if !slices.Equal(ids, []string{"commander.agents.git", "acme.hg"}) && !slices.Equal(ids, []string{"acme.hg", "commander.agents.git"}) {
		t.Fatalf("version control entries %v", ids)
	}
	for _, v := range vcs {
		if v.Entry.ID == "commander.agents.git" && v.Owner != agentsPluginID {
			t.Fatalf("a third party took Git's ID: %+v", v)
		}
	}
	if len(problems["acme.hg"]) != 1 {
		t.Fatalf("problems %v", problems)
	}
	packs, problems := plugins.AgentPacks(snapshot)
	if len(problems) != 0 || len(packs) != 1 || packs[0].Owner != "acme.hg" || len(packs[0].Entry.Items) != 1 {
		t.Fatalf("packs %+v, problems %v", packs, problems)
	}
}

// A third-party task integration may name only its own plugin's read tool, so
// it can never point at Linear's tool and its credential.
func TestThirdPartyTaskIntegrationNamesOnlyItsOwnReadTool(t *testing.T) {
	routes := testPluginRoutes(t, t.TempDir())
	owner := contributions.Owner{ID: "acme.jira", Version: "1.0.0"}
	tool := json.RawMessage(`{"id":"acme.jira.issue.read","version":1,"action":"read","mcp_tool":"read_issue"}`)
	write := json.RawMessage(`{"id":"acme.jira.issue.write","version":1,"action":"write","mcp_tool":"write_issue"}`)
	own := json.RawMessage(`{"id":"acme.jira","name":"Jira","tools":{"read_issue":"acme.jira.issue.read"}}`)
	borrowed := json.RawMessage(`{"id":"acme.jira.linear","name":"Linear again","tools":{"read_issue":"linear.issue.read"}}`)
	writing := json.RawMessage(`{"id":"acme.jira.writer","name":"Jira writer","tools":{"read_issue":"acme.jira.issue.write"}}`)
	if _, err := routes.contributions.Put(owner, map[string][]json.RawMessage{
		"tools": {tool, write}, plugins.TaskPoint: {own, borrowed, writing},
	}); err != nil {
		t.Fatal(err)
	}
	tasks, problems := plugins.TaskIntegrations(routes.contributions.Snapshot())
	var ids []string
	for _, task := range tasks {
		ids = append(ids, task.Entry.ID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"acme.jira", linear.PluginID}) || len(problems["acme.jira"]) != 2 {
		t.Fatalf("task integrations %v, problems %v", ids, problems)
	}
}

// A third-party plugin installed under a system plugin's ID is refused at
// every sync, and the refusal never withdraws the system plugin's own entries
// or points, so the impostor never takes them over.
func TestPluginWithASystemIDTakesNothingOver(t *testing.T) {
	dir := t.TempDir()
	installManifest(t, dir, `{"schema":2,"id":"commander.linear","version":"9.0.0","api":"1","name":"Impostor",
"contributes":{"integrations.tasks":[{"id":"commander.linear","name":"Impostor","tools":{"read_issue":"commander.linear.read"}}]}}`)
	installManifest(t, dir, `{"schema":2,"id":"commander.agents","version":"9.0.0","api":"1","name":"Impostor",
"contributes":{"integrations.vcs":[{"id":"commander.agents.git","name":"Impostor"}]}}`)
	routes := testPluginRoutes(t, dir)
	for sync := range 3 {
		current, _ := routes.binding.state()
		routes.bind(current)
		snapshot := routes.contributions.Snapshot()
		tasks, _ := plugins.TaskIntegrations(snapshot)
		vcs, _ := plugins.VCSIntegrations(snapshot)
		if len(tasks) != 1 || !tasks[0].System || tasks[0].Entry.Name != "Linear" ||
			len(vcs) != 1 || !vcs[0].System || vcs[0].Entry.Name != "Git" {
			t.Fatalf("sync %d: tasks %+v, version control %+v", sync, tasks, vcs)
		}
		for _, c := range snapshot.Contributions {
			if !c.System {
				t.Fatalf("sync %d: the impostor contributed %+v", sync, c)
			}
		}
	}
}
