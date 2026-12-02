package service

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuiltInStateRestartAndEndpointRollback(t *testing.T) {
	f := newFixture(t)
	const oldToken = "fixture-worker-token"
	statePath := filepath.Join(f.dir, "state.json")
	data, err := os.ReadFile("testdata/state-before-built-in-sections.json")
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := json.Marshal(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.ReplaceAll(data, []byte(`"@CHECKOUT@"`), checkout)
	data = bytes.ReplaceAll(data, []byte("@TOKEN@"), []byte(digest(oldToken)))
	if err := os.WriteFile(statePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	restart := func() {
		t.Helper()
		var err error
		f.api, err = New(f.dir, f.p)
		if err != nil {
			t.Fatal(err)
		}
	}
	readDisk := func(path string) ([]byte, legacyDatabase) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var state legacyDatabase
		if err := json.Unmarshal(raw, &state); err != nil {
			t.Fatal(err)
		}
		return raw, state
	}
	assertNoLaunch := func() {
		t.Helper()
		select {
		case spec := <-f.p.starts:
			t.Fatalf("unexpected launch of %s", spec.ID)
		case <-time.After(20 * time.Millisecond):
		}
	}
	assertOldSections := func(state legacyDatabase) {
		t.Helper()
		if len(state.Projects) != 1 || state.Projects[0].ID != "p-old" ||
			state.Permissions["q-old"] != (providerPermission{Turn: "turn-old", Request: "provider-old"}) ||
			state.OutputBatches["w-anchor"].Stream != "legacy" || len(state.OutputBatches) != 1 ||
			len(state.PromptParts) != 1 || len(state.PromptParts["op-queued"]) != 1 || state.PromptParts["op-queued"][0].Text != "a queued message" ||
			state.Tokens[digest(oldToken)] != "w-dirty" ||
			state.Receipts["old-retry"] != (retryReceipt{Intent: "prior-intent", Target: "q-old"}) ||
			state.WorkspaceHandoffs["old-handoff"] == nil {
			t.Fatalf("older sections failed to round-trip: %+v", state)
		}
	}

	restart()
	assertNoLaunch()
	raw, settled := readDisk(statePath)
	assertOldSections(settled)
	dirty := settled.Runs[1]
	worker := dirty.Workers[0]
	operation := worker.Control.Messages[0]
	if dirty.Title != "Recover this legacy run" || dirty.WorkerLimit != defaultWorkerLimit || worker.Client != "codex" ||
		worker.State != "unknown" || operation.Status != "delivery_unknown" || operation.End == nil ||
		operation.End.ConsoleInstance != "" || dirty.Requests[1].Status != "cancelled" {
		t.Fatalf("dirty startup failed to settle: run=%+v worker=%+v operation=%+v", dirty, worker, operation)
	}
	if settled.Runs[0].Workers[0].Output != "retained legacy output" || worker.Output != "" || worker.Console != nil ||
		bytes.Contains(raw, []byte("stale native output")) {
		t.Fatal("startup wrote the wrong output to disk")
	}
	questionRoute := "/v1/workers/w-dirty/questions/q-old"
	question := f.call("GET", questionRoute, oldToken, nil, 200, "")
	const oldQuestion = `{"id":"q-old","worker_id":"w-dirty","question":"Continue?","status":"pending","answer":"","choices":[{"id":"yes","label":"Yes"}],"provider_tool_call_id":"tool-old"}`
	if strings.TrimSpace(string(question)) != oldQuestion {
		t.Fatalf("older nested question changed wire shape: %s", question)
	}
	oldHandoffRoute := "/v1/network/workspace-handoffs/old-handoff"
	oldHandoff := f.call("GET", oldHandoffRoute, "", nil, 200, "")

	// Native output may be visible in memory while absent from state.json.
	const liveOutput = "native output present only in memory"
	f.call("POST", "/v1/workers/w-dirty/output", oldToken,
		map[string]any{"text": liveOutput, "events": []ConsoleEvent{{Kind: "text", Text: liveOutput}}}, 200, "")
	before := f.call("GET", "/v1/runs", "", nil, 200, "")
	workspaceSnapshot := func() []byte {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		w := &snapshotRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
		f.api.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/ag-ui/events", nil).WithContext(ctx))
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/event-stream" {
			t.Fatalf("unexpected workspace feed response: %d, %s", w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	feedBefore := workspaceSnapshot()
	if !bytes.Contains(feedBefore, []byte(liveOutput)) ||
		!bytes.Contains(feedBefore, []byte(oldQuestion)) ||
		bytes.Contains(feedBefore, []byte(`"provider_permissions"`)) ||
		bytes.Contains(feedBefore, []byte(`"workspace_handoffs"`)) ||
		bytes.Contains(feedBefore, []byte(`"tokens"`)) {
		t.Fatalf("workspace feed did not preserve its wire shape: %s", feedBefore)
	}
	raw, _ = readDisk(statePath)
	if !bytes.Contains(before, []byte(liveOutput)) || bytes.Contains(raw, []byte(liveOutput)) {
		t.Fatal("live native output did not exercise a difference between disk and rollback snapshots")
	}

	// Block the final rename without mocking persistence. The endpoint reserves
	// a Teams handoff, creates an Agents run, and issues a worker token.
	savedPath := filepath.Join(f.dir, "last-state.json")
	if err := os.Rename(statePath, savedPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(statePath, 0700); err != nil {
		t.Fatal(err)
	}
	handoffRoute := "/v1/network/workspace-handoffs/new-handoff"
	in := workspaceHandoffInput{Workspace: "workspace", Anchor: "r-anchor", Title: "Test handoff",
		Text: "Review the project.", ManualStart: true, ExpiresAt: time.Now().Add(time.Hour)}
	failed := f.call("POST", handoffRoute, "", in, 500, "")
	if !bytes.Contains(failed, []byte("persist Commander state: rename")) {
		t.Fatalf("handoff failed before the atomic write: %s", failed)
	}
	f.call("GET", handoffRoute, "", nil, 404, "")
	if got := f.call("GET", "/v1/runs", "", nil, 200, ""); !bytes.Equal(before, got) {
		t.Fatalf("rollback changed the Agents API or lost live output:\n before %s\n after %s", before, got)
	}
	if got := workspaceSnapshot(); !bytes.Equal(feedBefore, got) {
		t.Fatalf("failed write changed the workspace projection: %s", got)
	}
	if got := f.call("GET", questionRoute, oldToken, nil, 200, ""); !bytes.Equal(question, got) {
		t.Fatalf("rollback changed nested questions or credentials: %s", got)
	}
	if got := f.call("GET", oldHandoffRoute, "", nil, 200, ""); !bytes.Equal(oldHandoff, got) {
		t.Fatalf("rollback changed the older Teams record: %s", got)
	}
	if held, _ := readDisk(savedPath); !bytes.Equal(raw, held) {
		t.Fatal("failed write changed the last durable state")
	}
	if leftovers, err := filepath.Glob(filepath.Join(f.dir, ".state-*")); err != nil || len(leftovers) != 0 {
		t.Fatalf("failed rename left temporary files: %v (%v)", leftovers, err)
	}
	assertNoLaunch()

	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(savedPath, statePath); err != nil {
		t.Fatal(err)
	}
	accepted := workspaceHandoffOutput(t, f.call("POST", handoffRoute, "", in, http.StatusAccepted, ""))
	launched := f.launched()
	if !launched.WorkspaceCoordinator || launched.ID != accepted.Worker || launched.RunID != accepted.Run {
		t.Fatalf("retry launched the wrong coordinator: %+v", accepted)
	}
	persisted, committed := readDisk(statePath)
	assertOldSections(committed)
	if len(committed.Runs) != len(settled.Runs)+1 || len(committed.Tokens) != len(settled.Tokens)+1 ||
		len(committed.WorkspaceHandoffs) != len(settled.WorkspaceHandoffs)+1 ||
		committed.Tokens[digest(launched.Token)] != launched.ID ||
		bytes.Contains(persisted, []byte(liveOutput)) {
		t.Fatal("retry did not commit exactly one run, handoff and token while filtering native output")
	}

	restart()
	replayed := workspaceHandoffOutput(t, f.call("POST", handoffRoute, "", in, 200, ""))
	if accepted != replayed {
		t.Fatalf("restart changed the handoff receipt: %+v, want %+v", replayed, accepted)
	}
	f.call("GET", "/v1/runs/"+accepted.Run, launched.Token, nil, 200, "")
	assertNoLaunch()
}

// End the in-process stream after its first frame without opening a socket.
type snapshotRecorder struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w *snapshotRecorder) Flush() {
	w.ResponseRecorder.Flush()
	w.cancel()
}

func TestBuiltInStatePreservesEmptyFields(t *testing.T) {
	f := newFixture(t)
	statePath := filepath.Join(f.dir, "state.json")
	const empty = `{"runs":null,"tokens":null,"receipts":null,"output_batches":{},"provider_permissions":{},"prompt_parts":{},"workspace_handoffs":{}}`
	if err := os.WriteFile(statePath, []byte(empty), 0600); err != nil {
		t.Fatal(err)
	}
	var err error
	f.api, err = New(f.dir, f.p)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(f.call("GET", "/v1/runs", "", nil, 200, ""))); got != `{"runs":[]}` {
		t.Fatalf("older null runs did not load as an empty list: %s", got)
	}
	f.call("POST", "/v1/projects", "", map[string]string{"path": f.dir}, http.StatusCreated, "")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 5 || len(fields["projects"]) == 0 || len(fields["personal_workspace"]) == 0 ||
		string(fields["runs"]) != "[]" || string(fields["tokens"]) != "{}" || string(fields["receipts"]) != "{}" {
		t.Fatalf("required empties or omitted fields changed: %s", raw)
	}
}

func TestBuiltInStateDecodesMixedCaseKeysInInputOrder(t *testing.T) {
	dir := t.TempDir()
	const input = `{
		"runs": [{"id":"first"}],
		"RuNſ": [{"id":"last"}],
		"ToKeNs": {"kept":"w-kept","replaced":"w-first"},
		"tokens": {"replaced":"w-middle"},
		"TOKENS": {"replaced":"w-last"},
		"receipts": {"discarded":{"intent":"old","target":"old"}},
		"RECEIPTS": null,
		"Receipts": {"kept":{"intent":"new","target":"new"}},
		"WoRkSpAcE_HaNdOfFs": {"old":{"run":"r-first"}},
		"workspace_handoffs": {"old":{"run":"r-last"}},
		"ignored": {"nested":[null,{}]}
	}`
	var legacy legacyDatabase
	if err := json.Unmarshal([]byte(input), &legacy); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	s := newSectionTestService(nil)
	if err := s.load(dir); err != nil {
		t.Fatal(err)
	}
	runs, tokens, receipts, handoffs := s.agentsState().Runs, s.credentials.Tokens, s.credentials.Receipts, s.teamsState().WorkspaceHandoffs
	if len(runs) != 1 || runs[0].ID != "last" || runs[0].ID != legacy.Runs[0].ID ||
		!maps.Equal(tokens, legacy.Tokens) || tokens["kept"] != "w-kept" || tokens["replaced"] != "w-last" ||
		!maps.Equal(receipts, legacy.Receipts) || len(receipts) != 1 || receipts["kept"].Target != "new" ||
		handoffs["old"] == nil || handoffs["old"].Run != "r-last" || handoffs["old"].Run != legacy.WorkspaceHandoffs["old"].Run {
		t.Fatalf("mixed-case state did not match legacy decoding: runs=%v tokens=%v receipts=%v handoffs=%v", runs, tokens, receipts, handoffs)
	}
}
