package service

import (
	"encoding/json"
	"strings"
	"testing"

	"agentcommander/internal/contributions"
)

// A third-party plugin's entry to each app point of items 6.9 to 6.11 and
// 6.13 is published when it matches the point's schema, and held back with a
// reason when it does not.
func TestSurfacePointsPublishMatchingEntries(t *testing.T) {
	registry := contributions.New()
	if err := registerSystemPluginPoints(registry); err != nil {
		t.Fatal(err)
	}
	valid := map[string]string{
		"transcript.result_renderers": `{"tool":"acme.jira.search","shape":"table","items":"issues"}`,
		"transcript.tool_kinds":       `{"tool":"acme.jira.search","kind":"search","running":"Searching Jira","done":"Searched Jira","failed":"Couldn't search Jira"}`,
		"wall.tiles":                  `{"id":"acme.jira.open","title":"Open issues","page":"acme.jira.page","source":"acme.jira.count","opens":"acme.jira.board"}`,
		"wall.work_lists":             `{"id":"acme.jira.merge","title":"Merge candidates","page":"acme.jira.page","source":"acme.jira.merge_queue"}`,
		"pip.rows":                    `{"id":"acme.jira.row","title":"Open issues","figure":"12"}`,
		"composer.attachments":        `{"id":"acme.jira.issue","title":"Jira issue","page":"acme.jira.page","command":"attach"}`,
		"composer.commands":           `{"id":"acme.jira.triage","name":"triage","title":"Triage","expands":"Triage this issue."}`,
		"context.actions":             `{"id":"acme.jira.link","title":"Link an issue","on":"worker","page":"acme.jira.page","command":"link"}`,
		"toolbar.readouts":            `{"id":"acme.jira.sync","title":"Jira","figure":"Synced","tone":"working"}`,
		"search.providers":            `{"id":"acme.jira.search","title":"Jira issues","page":"acme.jira.page","command":"search","opens":"acme.jira.issue"}`,
		"onboarding.steps":            `{"id":"acme.jira.sign_in","title":"Sign in to Jira","opens":"acme.jira.board"}`,
		"open.handlers":               `{"id":"acme.jira.issue","title":"Jira issue","place":"acme.jira.board"}`,
		"url.handlers":                `{"id":"acme.jira.link_issue","name":"issue","opens":"acme.jira.issue"}`,
	}
	if len(valid) != len(agentsSurfacePoints)+len(shellPoints) {
		t.Fatalf("the test covers %d points; %d are declared", len(valid), len(agentsSurfacePoints)+len(shellPoints))
	}
	byPoint := map[string][]json.RawMessage{}
	for point, entry := range valid {
		byPoint[point] = []json.RawMessage{json.RawMessage(entry)}
	}
	owner := contributions.Owner{ID: "acme.jira", Version: "1.0.0"}
	if _, err := registry.Put(owner, byPoint); err != nil {
		t.Fatal(err)
	}
	if problems := registry.Problems(owner.ID); len(problems) != 0 {
		t.Fatalf("held back: %v", problems)
	}
	published := map[string]bool{}
	for _, entry := range registry.Snapshot().Contributions {
		if entry.Owner == owner.ID && !entry.System {
			published[entry.Point] = true
		}
	}
	for point := range valid {
		if !published[point] {
			t.Errorf("%s is not in the snapshot", point)
		}
	}

	invalid := map[string]string{
		"transcript.result_renderers": `{"tool":"acme.jira.search","shape":"html"}`,
		"wall.tiles":                  `{"id":"acme.jira.open","title":"Open issues","source":"acme.jira.count"}`,
		"wall.work_lists":             `{"id":"acme.jira.merge","title":"Merge candidates","page":"acme.jira.page"}`,
		"composer.commands":           `{"id":"acme.jira.x","name":"x","title":"X","expands":"x","page":"acme.jira.page","command":"x"}`,
		"url.handlers":                `{"id":"acme.jira.link_issue","name":"../x","opens":"acme.jira.issue"}`,
		"toolbar.readouts":            `{"id":"acme.jira.sync","title":"Jira","script":"alert(1)"}`,
	}
	byPoint = map[string][]json.RawMessage{}
	for point, entry := range invalid {
		byPoint[point] = []json.RawMessage{json.RawMessage(entry)}
	}
	if _, err := registry.Put(owner, byPoint); err != nil {
		t.Fatal(err)
	}
	problems := registry.Problems(owner.ID)
	if len(problems) != len(invalid) {
		t.Fatalf("want %d entries held back, got %v", len(invalid), problems)
	}
	for _, problem := range problems {
		if !strings.Contains(problem.Reason, "does not match the point's schema") {
			t.Errorf("%s: %s", problem.Point, problem.Reason)
		}
	}
	for _, entry := range registry.Snapshot().Contributions {
		if entry.Owner == owner.ID {
			t.Errorf("%s published an entry its schema refuses", entry.Point)
		}
	}
}
