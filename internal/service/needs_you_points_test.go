package service

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"agentcommander/internal/contributions"
	"agentcommander/internal/plugins"
	"agentcommander/internal/toolregistry"
	pluginapi "agentcommander/plugin-api"
)

func TestNeedsYouPointPublishesGuardFixture(t *testing.T) {
	registry := contributions.New()
	if err := registerSystemPluginPoints(registry); err != nil {
		t.Fatal(err)
	}
	if !registry.IsSystem("commander.needs_you") {
		t.Fatal("Needs You was not registered as a service system plugin")
	}
	raw, err := os.ReadFile("../../examples/plugins/demo/fixtures/guard/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := plugins.ParseManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	record := plugins.Record{ID: manifest.ID, Version: manifest.Version, Contributes: manifest.Contributes}
	byPoint, err := record.Contributions(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner := contributions.Owner{ID: record.ID, Version: record.Version}
	if _, err := registry.Put(owner, byPoint); err != nil {
		t.Fatal(err)
	}
	if problems := registry.Problems(owner.ID); len(problems) != 0 {
		t.Fatalf("guard fixture contributions held back: %v", problems)
	}
	for _, entry := range registry.Snapshot().Contributions {
		if entry.Point == needsYouRequestKindPoint && entry.Owner == owner.ID && !entry.System {
			var kind struct {
				Tool    string            `json:"tool"`
				Urgency string            `json:"urgency"`
				Verbs   map[string]string `json:"verbs"`
			}
			if err := json.Unmarshal(entry.Value, &kind); err != nil {
				t.Fatal(err)
			}
			if kind.Tool != "qa.guard.note_write" || kind.Urgency != "urgent" ||
				kind.Verbs["allow"] != "Write QA note" || kind.Verbs["deny"] != "Keep notes unchanged" {
				t.Fatalf("unexpected request kind %s", entry.Value)
			}
			return
		}
	}
	t.Fatal("the guard's request kind did not reach the snapshot")
}

func TestNeedsYouPointRejectsInvalidDisplayMetadata(t *testing.T) {
	registry := contributions.New()
	if err := registerNeedsYouPoints(registry); err != nil {
		t.Fatal(err)
	}
	owner := contributions.Owner{ID: "qa.guard", Version: "1.0.0"}
	byPoint := map[string][]json.RawMessage{
		needsYouRequestKindPoint: {
			json.RawMessage(`{"tool":"qa.guard.note_write"}`),
			json.RawMessage(`{"urgency":"urgent"}`),
			json.RawMessage(`{"tool":"qa.guard.*"}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","urgency":"asap"}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","answer":"allow"}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","verbs":{"always_allow":"Always allow"}}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","verbs":{"allow":"   "}}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","verbs":{"deny":"Refuse\nthis"}}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","verbs":{"deny":"Refuse\u202ethis"}}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","verbs":{"deny":"` + strings.Repeat("x", 65) + `"}}`),
		},
	}
	if _, err := registry.Put(owner, byPoint); err != nil {
		t.Fatal(err)
	}
	problems := registry.Problems(owner.ID)
	if want := len(byPoint[needsYouRequestKindPoint]) - 1; len(problems) != want {
		t.Fatalf("want %d invalid entries held back, got %v", want, problems)
	}
	for i, problem := range problems {
		if problem.Entry != i+1 || problem.Waiting || problem.Point != needsYouRequestKindPoint {
			t.Errorf("unexpected problem: %+v", problem)
		}
	}
	if got := registry.Snapshot().Contributions; len(got) != 1 || string(got[0].Value) != string(byPoint[needsYouRequestKindPoint][0]) {
		t.Fatalf("unexpected published entries: %+v", got)
	}
}

// approvalPlugin writes the frozen tool record and makes its package usable by
// a real host binding. Tests decline the call before the fixture executable
// would need to handle it.
func approvalPlugin(t *testing.T, state, version string, entries ...string) plugins.Record {
	t.Helper()
	const id = "acme.test"
	record := plugins.Record{
		ID: id, Name: "Approval fixture", Version: version, API: "1",
		Command: []string{"bin/server"},
		Tools: []plugins.ToolRecord{{
			ID: "acme.test.note_create", Version: 1, MCPTool: "echo",
			Description: "Create a note.", Action: toolregistry.Write,
			InputSchema: json.RawMessage(`{"type":"object"}`),
		}},
		Consent: &plugins.Consent{Capabilities: []plugins.ConsentItem{
			{Kind: plugins.ConsentProcess}, {Kind: plugins.ConsentWrite, Value: "acme.test.note_create"},
		}},
	}
	setApprovalKinds(&record, entries...)
	bin := filepath.Join(record.Dir(state), "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "server"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	var err error
	record.Digest, err = plugins.Digest(record.Dir(state))
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func setApprovalKinds(record *plugins.Record, entries ...string) {
	values := make([]json.RawMessage, len(entries))
	for i, entry := range entries {
		values[i] = json.RawMessage(entry)
	}
	record.Contributes = &pluginapi.ManifestV2Contributes{Extensions: map[string][]json.RawMessage{
		needsYouRequestKindPoint: values,
	}}
}

func replaceApprovalPlugins(t *testing.T, dir string, records ...plugins.Record) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"schema": 2, "plugins": records})
	if err != nil {
		t.Fatal(err)
	}
	replaceFile(t, filepath.Join(plugins.Root(dir), "installed.json"), string(raw))
}

func TestToolApprovalPresentationAndRetiredGeneration(t *testing.T) {
	dir := t.TempDir()
	initial := approvalPlugin(t, dir, "1.0.0", `{"tool":"acme.test.note_create","urgency":"urgent","verbs":{"allow":"Write the note","deny":"Keep it as is"}}`)
	replacement := approvalPlugin(t, dir, "2.0.0", `{"tool":"acme.test.note_create","urgency":"normal","verbs":{"allow":"Save the draft"}}`)
	marker := filepath.Join(dir, "initial-tool-executed")
	if err := os.WriteFile(filepath.Join(initial.Dir(dir), "bin", "server"), []byte("#!/bin/sh\nprintf invoked > "+strconv.Quote(marker)+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	var err error
	initial.Digest, err = plugins.Digest(initial.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	replaceApprovalPlugins(t, dir, initial)
	grantWriteTool(t, dir)
	host := plugins.NewHost(dir)
	t.Cleanup(host.Close)
	f := &fixture{t: t, dir: dir, p: recorder{make(chan LaunchSpec, 10), make(chan string, 10)}}
	f.api, err = NewWithTools(dir, f.p, ToolSource{Plugins: host})
	if err != nil {
		t.Fatal(err)
	}
	oldWorker := f.run()
	pending := f.startToolCall(context.Background(), oldWorker, `{"text":"fixture"}`)
	q := f.pendingApproval(oldWorker, "pending", nil)
	if q.ToolCall == nil || q.ToolCall.Version != 1 || q.ToolCall.Presentation == nil ||
		q.ToolCall.Presentation.Urgency != "urgent" || q.ToolCall.Presentation.Verbs == nil ||
		q.ToolCall.Presentation.Verbs.Allow != "Write the note" || q.ToolCall.Presentation.Verbs.Deny != "Keep it as is" {
		t.Fatalf("unexpected original approval call %+v", q.ToolCall)
	}
	// The host may start the fixture during discovery. Clear that marker so a
	// later process launch after the approval is observable separately.
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	replaceApprovalPlugins(t, dir, replacement)
	newWorker := f.run()
	f.call("POST", "/v1/requests/"+q.ID+"/reply", "", map[string]string{"answer": "allow"}, http.StatusOK, "")
	if result := receive(t, pending); result.code != http.StatusForbidden {
		t.Fatalf("retired pending call returned %d", result.code)
	}
	if result := receive(t, f.startToolCall(context.Background(), oldWorker, `{"text":"fixture"}`)); result.code != http.StatusForbidden {
		t.Fatalf("retired old worker returned %d", result.code)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("retired plugin was executed or its marker could not be checked: %v", err)
	}
	done := f.startToolCall(context.Background(), newWorker, `{"text":"fixture"}`)
	q = f.pendingApproval(newWorker, "pending", nil)
	if q.ToolCall == nil || q.ToolCall.Version != 1 || q.ToolCall.Presentation == nil ||
		q.ToolCall.Presentation.Urgency != "normal" || q.ToolCall.Presentation.Verbs == nil ||
		q.ToolCall.Presentation.Verbs.Allow != "Save the draft" || q.ToolCall.Presentation.Verbs.Deny != "" {
		t.Fatalf("unexpected replacement approval call %+v", q.ToolCall)
	}
	if !slices.Equal(q.Choices, []QuestionChoice{
		{ID: "allow", Label: "Allow this call"}, {ID: "deny", Label: "Refuse"},
	}) {
		t.Fatalf("presentation changed the reply choices: %+v", q.Choices)
	}
	reply := "/v1/requests/" + q.ID + "/reply"
	f.call("POST", reply, newWorker.Token, map[string]string{"answer": "allow"}, http.StatusForbidden, "")
	f.call("POST", reply, "", map[string]string{"answer": "Save the draft"}, http.StatusBadRequest, "")
	f.call("POST", reply, "", map[string]string{"answer": "deny"}, http.StatusOK, "")
	if got := refusalOf(t, receive(t, done)); got.Refused.By != "person" || got.Refused.Request != q.ID {
		t.Fatalf("unexpected refusal %+v", got)
	}
}

func TestToolApprovalPresentationFallsBackForUnownedOrAmbiguousEntries(t *testing.T) {
	const kind = `{"tool":"acme.test.note_create","verbs":{"allow":"Write the note"}}`
	for _, test := range []struct {
		name   string
		mutate func(*plugins.Record, *toolregistry.Descriptor)
		noHost bool
	}{
		{name: "foreign"},
		{name: "duplicate", mutate: func(record *plugins.Record, _ *toolregistry.Descriptor) {
			setApprovalKinds(record, kind, `{"tool":"acme.test.note_create","urgency":"urgent"}`)
		}},
		{name: "invalid", mutate: func(record *plugins.Record, _ *toolregistry.Descriptor) {
			setApprovalKinds(record, `{"tool":"acme.test.note_create","verbs":{"always_allow":"Always allow"}}`)
		}},
		{name: "read", mutate: func(record *plugins.Record, _ *toolregistry.Descriptor) {
			record.Tools[0].Action = toolregistry.Read
		}},
		{name: "unconsented", mutate: func(record *plugins.Record, _ *toolregistry.Descriptor) {
			record.Consent.Capabilities = nil
		}},
		{name: "wrong version", mutate: func(_ *plugins.Record, descriptor *toolregistry.Descriptor) {
			descriptor.Version++
		}},
		{name: "no live host", noHost: true, mutate: func(record *plugins.Record, _ *toolregistry.Descriptor) {
			setApprovalKinds(record, kind)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			owner := approvalPlugin(t, dir, "1.0.0", kind)
			foreign := plugins.Record{ID: "other.plugin", Name: "Other plugin", Version: "1.0.0"}
			packageDir := foreign.Dir(dir)
			if err := os.MkdirAll(packageDir, 0o700); err != nil {
				t.Fatal(err)
			}
			var err error
			foreign.Digest, err = plugins.Digest(packageDir)
			if err != nil {
				t.Fatal(err)
			}
			setApprovalKinds(&foreign, kind)
			descriptor := toolregistry.Descriptor{ID: owner.Tools[0].ID, Version: 1, Action: toolregistry.Write}
			if test.mutate != nil {
				test.mutate(&owner, &descriptor)
			} else {
				setApprovalKinds(&owner)
			}
			replaceApprovalPlugins(t, dir, owner, foreign)
			host := plugins.NewHost(dir)
			t.Cleanup(host.Close)
			var set *plugins.Set
			if test.noHost {
				set, err = plugins.Inspect(dir)
			} else {
				set, err = host.Read()
			}
			if err != nil {
				t.Fatal(err)
			}
			if metadata := toolApprovalPresentation(&toolGeneration{plugins: set}, descriptor); metadata != nil {
				t.Fatalf("unexpected metadata %+v", metadata)
			}
		})
	}
}
