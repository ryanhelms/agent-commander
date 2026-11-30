package plugins

import (
	"encoding/json"
	"testing"

	pluginapi "agentcommander/plugin-api"
)

func entry(point, owner string, system bool, value string) pluginapi.Contribution {
	return pluginapi.Contribution{Point: point, Owner: owner, OwnerVersion: "1.0.0", System: system, Value: json.RawMessage(value)}
}

func TestIntegrationIDsStayInTheOwnersNamespace(t *testing.T) {
	for _, c := range []struct {
		owner, id string
		ok        bool
	}{
		{"acme.hg", "acme.hg", true},
		{"acme.hg", "acme.hg.review", true},
		{"acme.hg", "acme.hgx", false},
		{"acme.hg", "commander.agents.git", false},
		{"commander.linear", "commander.linear", true},
		{"acme.hg", "hg", false},
	} {
		if err := CheckIntegrationID(c.owner, c.id); (err == nil) != c.ok {
			t.Errorf("%s by %s: %v", c.id, c.owner, err)
		}
	}
}

func TestIntegrationEntriesDropSharedIDs(t *testing.T) {
	snapshot := pluginapi.ContributionSnapshot{Contributions: []pluginapi.Contribution{
		entry(VCSPoint, "acme.hg", false, `{"id":"acme.hg","name":"Mercurial"}`),
		entry(VCSPoint, "acme.hg", false, `{"id":"acme.hg","name":"Mercurial again"}`),
		entry(VCSPoint, "acme.jj", false, `{"id":"acme.jj","name":"Jujutsu"}`),
	}}
	vcs, problems := VCSIntegrations(snapshot)
	if len(vcs) != 2 || vcs[0].Entry.Name != "Mercurial" || vcs[1].Entry.ID != "acme.jj" || len(problems["acme.hg"]) != 1 {
		t.Fatalf("entries %+v, problems %v", vcs, problems)
	}
}

func TestTaskIntegrationNeedsItsOwnPublishedReadTool(t *testing.T) {
	snapshot := pluginapi.ContributionSnapshot{Contributions: []pluginapi.Contribution{
		entry("tools", "acme.jira", false, `{"id":"acme.jira.read","version":1,"action":"read","mcp_tool":"read"}`),
		entry("tools", "acme.other", false, `{"id":"acme.other.read","version":1,"action":"read","mcp_tool":"read"}`),
		entry(TaskPoint, "acme.jira", false, `{"id":"acme.jira","name":"Jira","tools":{"read_issue":"acme.jira.read"}}`),
		entry(TaskPoint, "acme.jira", false, `{"id":"acme.jira.other","name":"Other","tools":{"read_issue":"acme.other.read"}}`),
		entry(TaskPoint, "acme.jira", false, `{"id":"acme.jira.missing","name":"Missing","tools":{"read_issue":"acme.jira.gone"}}`),
		// A system entry names a compiled tool, which is not in the snapshot.
		entry(TaskPoint, "commander.linear", true, `{"id":"commander.linear","name":"Linear","tools":{"read_issue":"linear.issue.read"}}`),
	}}
	tasks, problems := TaskIntegrations(snapshot)
	if len(tasks) != 2 || tasks[0].Entry.ID != "acme.jira" || tasks[1].Entry.ID != "commander.linear" || len(problems["acme.jira"]) != 2 {
		t.Fatalf("entries %+v, problems %v", tasks, problems)
	}
}

func TestAgentPackRepeatsNoItem(t *testing.T) {
	snapshot := pluginapi.ContributionSnapshot{Contributions: []pluginapi.Contribution{
		entry(PackPoint, "acme.review", false, `{"id":"acme.review","name":"Review","items":[{"kind":"prompt","id":"a","name":"A","file":"a.md"},{"kind":"skill","id":"a","name":"A again","file":"b.md"}]}`),
		entry(PackPoint, "acme.review", false, `{"id":"acme.review.ok","name":"Review","items":[{"kind":"instructions","id":"a","name":"A","file":"a.md"}]}`),
	}}
	packs, problems := AgentPacks(snapshot)
	if len(packs) != 1 || packs[0].Entry.ID != "acme.review.ok" || len(problems["acme.review"]) != 1 {
		t.Fatalf("packs %+v, problems %v", packs, problems)
	}
}
