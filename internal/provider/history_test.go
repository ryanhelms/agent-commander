package provider

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	model "agent-acp.local/sdks/go/model"
	"agent-acp.local/sdks/go/runtime"
	"agentcommander/internal/service"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestCancelledReplayWaitPreservesTheActiveReadersSlot(t *testing.T) {
	profile := acpProfile{Command: "/bin/echo", History: &acpHistory{Format: acpReplayHistory}}
	// Launch binds the resolved executable. On Linux /bin links to /usr/bin.
	bound := profile
	executable, err := profile.executable()
	if err != nil {
		t.Fatal(err)
	}
	bound.Command = executable
	ref := service.NativeSession{HarnessInstance: bound.instance("test"), SessionID: "retained"}
	local := &Local{acpProfiles: map[string]acpProfile{"test": profile}, replaySlot: make(chan struct{}, 1)}
	local.replaySlot <- struct{}{}
	for _, preview := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		var err error
		if preview {
			_, err = local.ReadConsoleHistory(ctx, ref, t.TempDir())
		} else {
			_, err = local.ReadNativeHistoryPage(ctx, ref, t.TempDir(), "", 1)
		}
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || len(local.replaySlot) != 1 {
			t.Fatalf("cancelled reader affected the active replay: %v", err)
		}
	}
}

func TestCodexThreadDetailsStayInSelectedProviderSource(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Codex app-server fixture requires Node")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	const peer = `#!/usr/bin/env node
require("node:readline").createInterface({input:process.stdin}).on("line", line => {
  const {id,method,params} = JSON.parse(line);
  if (method === "initialized") return;
  let result = {};
  if (method === "thread/read") {
    if (params.includeTurns !== false) process.exit(2);
    result = {thread:{id:params.threadId,cwd:"/private/selected-thread"},extra:{retained:null}};
  }
  if (method === "thread/turns/list") result = {data:[]};
  process.stdout.write(JSON.stringify({id,result})+"\n");
});
`
	if err := os.WriteFile(bin, []byte(peer), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_PATH", bin)
	local := &Local{}
	ref := service.NativeSession{HarnessInstance: "local-codex", SessionID: "fixture"}
	events, err := local.ReadConsoleHistory(t.Context(), ref, dir)
	if err != nil || len(events) != 1 {
		t.Fatalf("missing thread details row: %d events, err %v", len(events), err)
	}
	event := events[0]
	if event.Text != "Codex thread details" || event.ACP == nil || event.ACP.Source != "provider" || event.ACP.Cursor == "" {
		t.Fatalf("thread details preview has no scoped source link: %+v", event)
	}
	raw, err := local.ReadNativeHistoryPage(t.Context(), ref, dir, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	var page model.ReadHistoryResponse
	if err := protojson.Unmarshal(raw, &page); err != nil || len(page.Observations) != 1 {
		t.Fatalf("unreadable source page: %v", err)
	}
	record := page.Observations[0]
	source := record.GetExtension()
	if record.Cursor != event.ACP.Cursor || record.GetSession().GetSessionId() != ref.SessionID ||
		source.GetType() != "codex.history.thread" || !strings.Contains(string(source.Data), "/private/selected-thread") ||
		!strings.Contains(string(source.Data), `"retained":null`) {
		t.Fatal("the selected thread original lost its properties or its preview identity")
	}
	selected, err := local.ReadNativeHistoryRecord(t.Context(), ref, dir, "", event.ACP.Cursor)
	if err != nil || string(selected) != string(raw) {
		t.Fatal("exact lookup lost the original observation")
	}
}

func TestSelectHistoryRecordDoesNotSubstituteAnotherRecord(t *testing.T) {
	native := service.NativeSession{HarnessInstance: "profile", SessionID: "local"}
	record := func(session, cursor string) *model.Observation {
		return &model.Observation{
			Session: &model.SessionRef{HarnessInstance: "profile", SessionId: session},
			Cursor:  cursor, Event: &model.Observation_Text{Text: &model.TextUpdate{Text: session}},
		}
	}
	wanted, neighbor, foreign := record("local", "target"), record("local", "other"), record("foreign", "target")
	page := &model.ReadHistoryResponse{Observations: []*model.Observation{foreign, neighbor, wanted}, NextCursor: "next"}
	exact := selectHistoryRecord(page, native, "target")
	if len(exact.Observations) != 1 || exact.Observations[0] != wanted || exact.NextCursor != "" {
		t.Fatal("lookup did not isolate the selected original")
	}
	for _, rows := range [][]*model.Observation{{}, {foreign, neighbor}, {wanted, wanted}} {
		selected := selectHistoryRecord(&model.ReadHistoryResponse{Observations: rows}, native, "target")
		if len(selected.Observations) != 1 || selected.Observations[0].GetGap() == nil ||
			selected.Observations[0].GetSession().GetSessionId() != native.SessionID || selected.NextCursor != "" {
			t.Fatal("absent or ambiguous identity failed to produce a scoped gap")
		}
	}
}

func TestConsoleHistoryPreservesGapWithoutLinkingAnotherRecord(t *testing.T) {
	const reason = "Some provider history is no longer available."
	unrelatedCursor := "unrelated-source"
	exact := func(cursor string) *model.Observation {
		return &model.Observation{Cursor: cursor, Event: &model.Observation_Extension{Extension: &model.Extension{
			Type: runtime.ACPReplaySource, MediaType: "application/json",
			Data: []byte(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"` + reason + `"}}`),
		}}}
	}
	events, err := projectConsoleHistory(func(cursor string) (*model.ReadHistoryResponse, error) {
		switch cursor {
		case "":
			return &model.ReadHistoryResponse{NextCursor: "next", Observations: []*model.Observation{{
				Cursor: "gap-boundary", SourceCursor: &unrelatedCursor,
				SourceRecord: &model.Extension{Type: "provider/private-gap-evidence", Data: []byte("private evidence")},
				Event:        &model.Observation_Gap{Gap: &model.HistoryGap{Reason: reason}},
			}}}, nil
		case "next":
			return &model.ReadHistoryResponse{Observations: []*model.Observation{
				exact("standalone-source"),
				{Event: &model.Observation_Text{Text: &model.TextUpdate{Speaker: model.Speaker_SPEAKER_ASSISTANT, Text: reason}}},
				exact("ordinary-source"),
			}}, nil
		default:
			t.Fatalf("unexpected page cursor %q", cursor)
			return nil, nil
		}
	})
	if err != nil || len(events) != 3 {
		t.Fatalf("expected gap, standalone replay record, and linked text, got %d events: %v", len(events), err)
	}
	gap := events[0]
	if gap.Kind != "output" || gap.Text != reason || gap.ACP == nil ||
		gap.ACP.Kind != "agentacp.gap" || gap.ACP.Source != "provider" || gap.ACP.Cursor != "" || gap.ACP.PageCursor != "" {
		t.Errorf("gap lost its type or advertised a source: %+v (activity %+v)", gap, gap.ACP)
	}
	for i, want := range []string{"standalone-source", "ordinary-source"} {
		event := events[i+1]
		if event.Kind != "text" || event.Text != reason || event.ACP == nil ||
			event.ACP.Kind != "agent_message_chunk" || event.ACP.Source != "provider" || event.ACP.Cursor != want {
			t.Errorf("expected replay text linked to %q, got %+v (activity %+v)", want, event, event.ACP)
		}
	}
}

func TestNativeHistoryPageKeepsProviderExtensions(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Claude history adapter requires Node")
	}
	dir := t.TempDir()
	t.Setenv("AGENT_ACP_HARNESS_DIR", dir)
	sdk := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-agent-sdk")
	if err := os.MkdirAll(sdk, 0700); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"package.json": `{"type":"module","exports":"./sdk.mjs"}`,
		"sdk.mjs": `export async function getSessionMessages(id, options) {
			if (id !== "fixture") throw Error("wrong session");
			return [{type:"assistant",uuid:"native-envelope",futureMessage:{ordinal:"9007199254740993"},message:{content:[
				{type:"text",text:"first"},
				{type:"future_attachment",payload:{title:"complete payload"}}
			]}}].slice(options.offset, options.offset + options.limit);
		}`,
	} {
		if err := os.WriteFile(filepath.Join(sdk, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	local := &Local{}
	ref := service.NativeSession{HarnessInstance: "local-claude", SessionID: "fixture"}
	cursor := ""
	var sourceCursor string
	for i := 0; i < 2; i++ {
		raw, err := local.ReadNativeHistoryPage(context.Background(), ref, dir, cursor, 1)
		if err != nil {
			t.Fatal(err)
		}
		var page model.ReadHistoryResponse
		if err := protojson.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Observations) != 1 {
			t.Fatalf("expected one observation: %s", raw)
		}
		observation := page.Observations[0]
		if i == 0 {
			sourceCursor = observation.GetSourceCursor()
			body := string(observation.GetSourceRecord().GetData())
			if sourceCursor == "" || sourceCursor != observation.Cursor || !strings.Contains(body, "native-envelope") || !strings.Contains(body, "9007199254740993") {
				t.Fatalf("provider envelope lost its identity or original fields: %s", body)
			}
		} else if observation.GetSourceCursor() != sourceCursor || observation.GetSourceRecord() != nil {
			t.Fatal("the next page must reference the original envelope once")
		}
		if i == 0 && (observation.GetText().GetText() != "first" || page.NextCursor == "") {
			t.Fatalf("missing first item or cursor: %s", raw)
		}
		if i == 1 && (!strings.Contains(string(observation.GetExtension().GetData()), "complete payload") || page.NextCursor != "") {
			t.Fatalf("missing attachment extension or unexpected cursor: %s", raw)
		}
		cursor = page.NextCursor
	}
	preview, err := local.ReadConsoleHistory(context.Background(), ref, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview) != 2 || preview[1].Kind != "output" || !strings.Contains(preview[1].Text, "complete payload") {
		t.Fatalf("provider extension missing from the console preview: %+v", preview)
	}
	for _, event := range preview {
		if event.ACP == nil || event.ACP.Source != "provider" || event.ACP.Cursor != sourceCursor {
			t.Fatal("a restored row cannot open its provider envelope")
		}
	}
}

func TestProviderStderrKeepsPartialLine(t *testing.T) {
	s := &screen{}
	writer := &lineWriter{s: s}
	_, _ = writer.Write([]byte("first\npar"))
	_, _ = writer.Write([]byte("tial"))
	writer.flush()
	writer.flush()
	if len(s.events) != 2 || s.events[0].Kind != "output" ||
		s.events[0].Text != "[Provider stderr] first" || s.events[1].Text != "[Provider stderr] partial" {
		t.Fatalf("unexpected stderr projection: %+v", s.events)
	}
}

func TestRetainedCodexItemProjectsOnlyAnIdentifiedInvocation(t *testing.T) {
	for _, tc := range []struct {
		record, arguments, output string
		hasCall                   bool
	}{
		{`{"type":"mcpToolCall","id":"call","arguments":{"folder":"docs"},"result":{"text":"receipt"},"error":null}`, `{"folder":"docs"}`, `{"text":"receipt"}`, true},
		{`{"type":"commandExecution","id":"call","command":"pwd","aggregatedOutput":"/workspace"}`, "pwd", "/workspace", true},
		{`{"type":"functionCallOutput","id":"call","output":"done"}`, "", "summary", false},
		{`{"type":"mcpToolCall","id":"another","arguments":{},"result":{}}`, "", "summary", false},
	} {
		obs := &model.Observation{SourceRecord: &model.Extension{Type: "codex.history.item", Data: []byte(tc.record)}}
		result := service.ConsoleEvent{Kind: "tool_result", Phase: "completed", ToolID: "call", Name: "tool", Text: "summary"}
		call, ok := retainedCodexCall(obs, &result)
		if ok != tc.hasCall || call.Text != tc.arguments || result.Text != tc.output || ok && call.ToolID != result.ToolID {
			t.Errorf("incorrect call/result for %s: %+v / %+v", tc.record, call, result)
		}
	}
}

func TestConsoleHistoryPreservesBoundFormNameAndTypedClaudeSignals(t *testing.T) {
	root := &model.SessionRef{HarnessInstance: "fixture-harness", SessionId: "fixture-session"}
	tool := func(call, sourceSession string) *model.Observation {
		return &model.Observation{
			Session: root, Cursor: call,
			SourceRecord: &model.Extension{Type: runtime.ACPUpdateParamsSource, MediaType: "application/json",
				Data: []byte(`{"sessionId":"` + sourceSession + `","update":{"sessionUpdate":"tool_call","toolCallId":"` + call + `","title":"Review plan","name":"ExitPlanMode","kind":"switch_mode"}}`)},
			Event: &model.Observation_Tool{Tool: &model.ToolActivity{CallId: call, Name: "Review plan"}},
		}
	}
	text := func(body string) *model.Observation {
		return &model.Observation{
			SourceRecord: &model.Extension{Type: "claude.history.message", MediaType: "application/json", Data: []byte(body)},
			Event:        &model.Observation_Text{Text: &model.TextUpdate{Speaker: model.Speaker_SPEAKER_ASSISTANT, Text: "Request was limited. Private tail."}},
		}
	}
	hook := &model.Observation{Event: &model.Observation_Extension{Extension: &model.Extension{
		Type: "claude.journal.system", MediaType: "application/json",
		Data: []byte(`{"type":"system","subtype":"hook_blocking_error","content":"The hook blocked the request.","stdout":"Private hook output."}`),
	}}}
	observations := []*model.Observation{
		tool("bound", root.SessionId), tool("unrelated", "another-session"),
		text(`{"type":"assistant","isApiErrorMessage":true}`),
		text(`{"type":"assistant"}`), hook,
	}
	events, err := projectConsoleHistory(func(string) (*model.ReadHistoryResponse, error) {
		return &model.ReadHistoryResponse{Observations: observations}, nil
	})
	if err != nil || len(events) != len(observations) {
		t.Fatalf("got %d replay events: %v", len(events), err)
	}
	if events[0].Name != "ExitPlanMode" || events[1].Name != "Review plan" {
		t.Errorf("form identity did not follow the exact tool source: %q, %q", events[0].Name, events[1].Name)
	}
	if events[2].ProviderSignal != service.ProviderModelAPIError || events[2].Text != "Request was limited." {
		t.Errorf("API error did not retain a bounded typed preview: %+v", events[2])
	}
	if events[3].ProviderSignal != "" || events[3].Text != "Request was limited. Private tail." {
		t.Errorf("ordinary assistant text changed: %+v", events[3])
	}
	if events[4].ProviderSignal != service.ProviderHookBlocked || events[4].Text != "The hook blocked the request." {
		t.Errorf("hook did not retain its typed preview: %+v", events[4])
	}
}

func TestConsoleHistoryKeepsChildPreviewAndUnrelatedOriginalSeparate(t *testing.T) {
	const harness, root = "fixture-harness", "fixture-root"
	const announcement = `{"sessionUpdate":"subagent_update","sessionId":"fixture-child","state":{"state":"running"}}`
	typed := &model.Observation{
		Session: &model.SessionRef{HarnessInstance: harness, SessionId: root},
		SourceRecord: &model.Extension{Type: runtime.ACPUpdateParamsSource, MediaType: "application/json",
			Data: []byte(`{"sessionId":"fixture-root","update":` + announcement + `}`)},
		Event: &model.Observation_SessionUpdate{SessionUpdate: &model.SessionUpdate{}},
	}
	exact := func(record string) *model.Observation {
		return childEvidenceObservation(harness, root, "exact-source", runtime.ACPReplaySource, record)
	}
	t.Run("unrelated", func(t *testing.T) {
		rows, err := projectConsoleHistory(func(string) (*model.ReadHistoryResponse, error) {
			return &model.ReadHistoryResponse{Observations: []*model.Observation{
				typed, exact(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Another record"}}`),
			}}, nil
		})
		if err != nil || len(rows) != 2 || rows[0].ACP.Child == nil || rows[0].ACP.Cursor != "" ||
			rows[1].ACP.Cursor != "exact-source" || rows[1].Text != "Another record" {
			t.Fatalf("unrelated original replaced or modified the child preview: %+v, %v", rows, err)
		}
	})
	t.Run("exact child", func(t *testing.T) {
		rows, err := projectConsoleHistory(func(cursor string) (*model.ReadHistoryResponse, error) {
			if cursor == "" {
				return &model.ReadHistoryResponse{Observations: []*model.Observation{typed}, NextCursor: "second-page"}, nil
			}
			return &model.ReadHistoryResponse{Observations: []*model.Observation{exact(announcement)}}, nil
		})
		if err != nil || len(rows) != 1 || rows[0].ACP.Child == nil || rows[0].ACP.Cursor != "exact-source" ||
			rows[0].ACP.PageCursor != "second-page" || rows[0].Sequence != 1 {
			t.Fatalf("exact child original did not replace its preview in place: %+v, %v", rows, err)
		}
	})
}

func TestConsoleHistoryPreservesChildEvidenceAndExactSourcePage(t *testing.T) {
	const harness, root = "private-harness", "private-root"
	const announcement = `{"sessionUpdate":"subagent_update","sessionId":"private-child","title":"private title","state":{"state":"running"}}`
	first := childEvidenceObservation(harness, root, "announcement", runtime.ACPUpdateParamsSource,
		`{"sessionId":"private-root","update":`+announcement+`}`)
	first.SourceCursor = &first.Cursor
	refusal := childEvidenceObservation(harness, root, "refusal", runtime.ACPChildPermissionSource,
		`{"sessionId":"private-child","toolCall":{"title":"private title"}}`)
	refusal.SourceCursor = &refusal.Cursor
	update := childEvidenceObservation(harness, root, "update", runtime.ACPChildUpdateSource,
		`{"sessionId":"private-child","update":{"sessionUpdate":"state_update","state":"idle","stopReason":"end_turn"}}`)
	unrelated := childEvidenceObservation(harness, root, "unrelated", runtime.ACPUpdateParamsSource,
		`{"sessionId":"other-root","update":`+announcement+`}`)
	unrelated.SourceCursor = &unrelated.Cursor
	otherRoot := childEvidenceObservation(harness, "other-root", "update", runtime.ACPChildUpdateSource, string(update.GetExtension().Data))
	pages := map[string]*model.ReadHistoryResponse{
		"":     {NextCursor: "page", Observations: []*model.Observation{first}},
		"page": {Observations: []*model.Observation{refusal, update, unrelated}},
	}
	rows, err := projectConsoleHistory(func(cursor string) (*model.ReadHistoryResponse, error) {
		return pages[cursor], nil
	})
	if err != nil || len(rows) != 4 {
		t.Fatalf("child replay returned %d rows: %v", len(rows), err)
	}
	live := acpExtensionEvent(first, "live").ACP.Child
	if live == nil {
		t.Fatal("missing live identity")
	}
	for i, original := range []*model.Observation{first, refusal, update, unrelated} {
		activity := rows[i].ACP
		if activity == nil || !activity.Valid() || activity.Source != "provider" || activity.Cursor != original.Cursor || activity.TurnID != original.TurnId {
			t.Fatalf("replay row %d lost its original reference: %+v", i, activity)
		}
		page, state := "", "running"
		switch original {
		case refusal:
			page, state = "page", "blocked"
		case update:
			page, state = "page", "completed"
		case unrelated:
			page = "page"
		}
		if activity.PageCursor != page {
			t.Fatalf("record %s has page %q, want %q", activity.Cursor, activity.PageCursor, page)
		}
		if original == unrelated {
			if activity.Child != nil {
				t.Fatalf("wrong-root replay gained child evidence: %+v", activity.Child)
			}
		} else if activity.Child == nil || activity.Child.ID != live.ID || activity.Child.State != state {
			t.Fatalf("wrong replay child or state: %+v", activity.Child)
		}
		selected := selectHistoryRecord(&model.ReadHistoryResponse{Observations: append([]*model.Observation{otherRoot}, pages[page].Observations...)},
			service.NativeSession{HarnessInstance: harness, SessionID: root}, activity.Cursor)
		if selected.GetObservations()[0] != original {
			t.Fatalf("source lookup selected another observation for %s", activity.Cursor)
		}
	}
	public, err := json.Marshal(rows)
	if err != nil || strings.Contains(string(public), "private") {
		t.Fatalf("raw child data reached the replay preview: %s, %v", public, err)
	}
}
