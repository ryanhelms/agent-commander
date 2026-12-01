package service

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"agentcommander/internal/pluginstate"
	pluginapi "agentcommander/plugin-api"
)

const testPlugin = "commander.example"

func testSection() pluginstate.Section {
	return pluginstate.Section{StateSection: pluginapi.StateSection{
		ID: "commander.example.counts", Version: 1, Scope: pluginapi.StateSectionScopeDevice,
		Schema: json.RawMessage(`{"type":"object","properties":{"count":{"type":"integer"}}}`),
	}}
}

// A plugin's state survives a failed core mutation (plan item 5.1): the
// rollback after a failed persist restores the run state only, so a section
// written before or during the mutation, and the plugin's projection, stay.
func TestPluginStateSurvivesAFailedCoreMutation(t *testing.T) {
	dir := t.TempDir()
	s := newSectionTestService(nil)
	if err := s.load(dir); err != nil {
		t.Fatal(err)
	}
	s.pluginState = pluginstate.Open(filepath.Join(dir, pluginstate.DirName))
	section, err := s.registerStateSection(testPlugin, testSection())
	if err != nil {
		t.Fatal(err)
	}
	if err := section.Set("", json.RawMessage(`{"count":1}`)); err != nil {
		t.Fatal(err)
	}
	statePath := s.path
	// The core state file cannot be written: its folder does not exist.
	s.path = filepath.Join(dir, "missing", "state.json")
	mutate := s.handle(func(*http.Request, string) (outcome, error) {
		s.agentsState().Runs = append(s.agentsState().Runs, &Run{ID: "unsaved"})
		if err := section.Set("", json.RawMessage(`{"count":2}`)); err != nil {
			return outcome{}, err
		}
		if err := s.projectPlugin(testPlugin, map[string]int{"count": 2}); err != nil {
			return outcome{}, err
		}
		return changed(map[string]string{}), nil
	})
	w := httptest.NewRecorder()
	mutate.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/example", strings.NewReader(`{}`)))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("failed mutation = %d: %s", w.Code, w.Body.String())
	}
	if len(s.agentsState().Runs) != 0 {
		t.Fatalf("the run state was not rolled back: %d runs", len(s.agentsState().Runs))
	}
	if v, err := section.Get(""); err != nil || string(v) != `{"count":2}` {
		t.Fatalf("section after the failed mutation = %s, %v", v, err)
	}
	if got := string(s.pluginProjections[testPlugin]); got != `{"count":2}` {
		t.Fatalf("projection after the failed mutation = %s", got)
	}
	// The section is on disk, outside state.json, for the next service.
	reopened := newSectionTestService(nil)
	if err := reopened.load(dir); err != nil {
		t.Fatal(err)
	}
	reopened.pluginState = pluginstate.Open(filepath.Join(dir, pluginstate.DirName))
	again, err := reopened.registerStateSection(testPlugin, testSection())
	if err != nil {
		t.Fatal(err)
	}
	if v, err := again.Get(""); err != nil || string(v) != `{"count":2}` {
		t.Fatalf("section after reopening = %s, %v", v, err)
	}
	if len(reopened.agentsState().Runs) != 0 {
		t.Fatal("the failed run reached state.json")
	}
	// A later core mutation that succeeds leaves the section alone.
	s.path = statePath
	w = httptest.NewRecorder()
	s.handle(func(*http.Request, string) (outcome, error) {
		s.agentsState().Runs = append(s.agentsState().Runs, &Run{ID: "saved"})
		return changed(map[string]string{}), nil
	}).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/example", strings.NewReader(`{}`)))
	if w.Code != http.StatusOK || len(s.agentsState().Runs) != 1 {
		t.Fatalf("later mutation = %d, %d runs", w.Code, len(s.agentsState().Runs))
	}
	if v, _ := section.Get(""); string(v) != `{"count":2}` {
		t.Fatalf("section after a later mutation = %s", v)
	}
}

func TestPluginProjectionSectionsInTheWorkspaceFeed(t *testing.T) {
	run := &Run{ID: "r", Workers: []*Worker{{ID: "w", RunID: "r"}}}
	s := newSectionTestService(nil, run)
	incremental, before, err := s.subscribeWorkspace(true)
	if err != nil {
		t.Fatal(err)
	}
	defer incremental.close()
	legacy, _, err := s.subscribeWorkspace(false)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.close()
	if bytes.Contains(before, []byte(`"plugins"`)) {
		t.Fatalf("the snapshot has a plugins member before any plugin projects: %s", before)
	}
	delta := func(sub *workspaceSubscription) []aguiPatch {
		t.Helper()
		select {
		case <-sub.wake:
		default:
			t.Fatal("workspace subscriber missed a projection change")
		}
		frame, advanced, err := sub.nextFrame()
		if err != nil || !advanced {
			t.Fatalf("workspace frame did not advance: %v", err)
		}
		var event struct{ Delta []aguiPatch }
		if err := json.Unmarshal(bytes.TrimSpace(bytes.TrimPrefix(frame, []byte("data: "))), &event); err != nil {
			t.Fatalf("frame %q: %v", frame, err)
		}
		return event.Delta
	}
	if err := s.projectPlugin(testPlugin, map[string]int{"count": 1}); err != nil {
		t.Fatal(err)
	}
	if d := delta(incremental); len(d) != 1 || d[0].Op != "add" || d[0].Path != "/plugins" {
		t.Fatalf("first projection = %+v", d)
	}
	if err := s.projectPlugin("commander.other", []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if d := delta(incremental); len(d) != 1 || d[0].Op != "add" || d[0].Path != "/plugins/commander.other" {
		t.Fatalf("second plugin = %+v", d)
	}
	if err := s.projectPlugin("commander.other", []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if _, advanced, err := incremental.nextFrame(); err != nil || advanced {
		t.Fatalf("an unchanged projection advanced the feed: %v", err)
	}
	if err := s.projectPlugin("commander.other", nil); err != nil {
		t.Fatal(err)
	}
	if d := delta(incremental); len(d) != 1 || d[0].Op != "remove" || d[0].Path != "/plugins/commander.other" {
		t.Fatalf("removed plugin = %+v", d)
	}
	// A legacy reader receives the whole member.
	if d := delta(legacy); len(d) != 1 || d[0].Op != "add" || d[0].Path != "/plugins" {
		t.Fatalf("legacy delta = %+v", d)
	}
	snapshot, _ := incremental.feed.snapshot(true, false)
	if !bytes.Contains(snapshot, []byte(`"runs":[`)) || !bytes.Contains(snapshot, []byte(`,"plugins":{"commander.example":{"count":1}}}}`)) {
		t.Fatalf("snapshot = %s", snapshot)
	}
	// A new feed starts from the plugins' current sections.
	fresh := &workspaceProjection{plugins: s.pluginProjectionsCopy()}
	fresh.rebuild(s.agentsState().Runs)
	if again, _ := fresh.snapshot(false, false); !bytes.Contains(again, []byte(`"plugins":{"commander.example":{"count":1}}`)) {
		t.Fatalf("fresh snapshot = %s", again)
	}
	if err := s.projectPlugin("Not An ID", 1); err == nil {
		t.Fatal("projected under a malformed plugin ID")
	}
}
