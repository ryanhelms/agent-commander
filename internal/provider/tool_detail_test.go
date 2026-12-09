package provider

import (
	"strings"
	"testing"

	"agentcommander/internal/acpprocessor"
	"agentcommander/internal/service"
)

func collectScreen(t *testing.T, run func(*screen)) outputBatch {
	t.Helper()
	s := &screen{batches: make(chan outputBatch, 32)}
	run(s)
	s.mu.Lock()
	s.queueLocked(nil)
	s.mu.Unlock()
	close(s.batches)
	var all outputBatch
	for batch := range s.batches {
		all.Events = append(all.Events, batch.Events...)
		all.Details = append(all.Details, batch.Details...)
	}
	return all
}

func TestClaudeStreamKeepsStatusCallAndDetails(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"look first"},{"type":"tool_use","id":"s1","name":"mcp__commander__commander_status","input":{"wait_seconds":30}},{"type":"tool_use","id":"b1","name":"Bash","input":{"command":"ls","description":"List files"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"s1","content":"status unavailable","is_error":true},{"type":"tool_result","tool_use_id":"b1","content":"a.go"}]}}`,
		`{"type":"result","subtype":"success","result":""}`,
	}, "\n")
	got := collectScreen(t, func(s *screen) {
		if err := render(strings.NewReader(stream), s); err != nil {
			t.Fatal(err)
		}
	})
	if len(got.Events) != 4 || got.Events[0].Kind != "tool_call" || got.Events[0].ToolID != "s1" ||
		got.Events[0].Name != "commander_status" || got.Events[2].Kind != "tool_result" ||
		got.Events[2].ToolID != "s1" || got.Events[2].Phase != "failed" {
		t.Fatalf("status call and result were not paired: %+v", got.Events)
	}
	byName := map[string]service.ToolDetail{}
	results := map[string]service.ToolDetail{}
	var thought service.ToolDetail
	for _, d := range got.Details {
		switch {
		case d.Kind == "thought":
			thought = d
		case d.Result != "":
			results[d.Key] = d
		default:
			byName[d.Name] = d
		}
	}
	if thought.Result != "look first" || thought.StartedAt != "" || *thought.Event != -1 {
		t.Fatalf("thought: %+v", thought)
	}
	if status := byName["commander_status"]; status.Key != "s1" || status.Input != `{"wait_seconds":30}` ||
		status.StartedAt == "" || *status.Event != 0 {
		t.Fatalf("status call: %+v", status)
	}
	if result := results["s1"]; result.Result != "status unavailable" || result.EndedAt == "" || *result.Event != 1 {
		t.Fatalf("status result: %+v", result)
	}
	if bash := byName["Bash"]; !strings.Contains(bash.Input, `"description":"List files"`) || bash.StartedAt == "" || *bash.Event != 0 {
		t.Fatalf("shell call: %+v", bash)
	}
	if result := results["b1"]; result.Result != "a.go" || result.EndedAt == "" || *result.Event != 2 {
		t.Fatalf("shell result: %+v", result)
	}
}

func TestWireToolDetailKeepsFullValues(t *testing.T) {
	long := strings.Repeat("z", 40<<10)
	d := wireToolDetail([]byte(`{"sessionUpdate":"tool_call","toolCallId":"c","title":"Run","kind":"execute","rawInput":{"command":"` + long + `"},"content":[]}`))
	if d == nil || d.Key != "c" || d.ToolKind != "execute" || !strings.Contains(d.Input, long) || d.Content != "" {
		t.Fatalf("detail: %+v", d)
	}
	if wireToolDetail([]byte(`{"sessionUpdate":"agent_message_chunk"}`)) != nil {
		t.Fatal("a message chunk is not a tool call")
	}
}

func TestWireToolDetailKeepsTheExactSingleLocation(t *testing.T) {
	const prefix = `{"sessionUpdate":"tool_call_update","toolCallId":"read-1","rawOutput":"file text"`
	capture := wireToolDetail([]byte(prefix + `,"locations":[{"path":"/private/tmp/Claude ACP proof/compact-1.txt","line":7}]}`))
	want := service.ToolLocation{Path: "/private/tmp/Claude ACP proof/compact-1.txt", Line: 7}
	if capture == nil || capture.Key != "read-1" || capture.Location == nil || *capture.Location != want {
		t.Fatalf("captured location: %#v", capture)
	}
	if omitted := wireToolDetail([]byte(prefix + "}")); omitted == nil || omitted.Location != nil {
		t.Fatalf("omitted location: %#v", omitted)
	}
	for _, locations := range []string{
		`[]`, `null`, `{}`, `[null]`, `[{"path":"/a"}]`,
		`[{"path":"relative","line":7}]`, `[{"path":"/a","line":0}]`,
		`[{"path":"/a","line":7},{"path":"/b","line":8}]`,
	} {
		detail := wireToolDetail([]byte(prefix + `,"locations":` + locations + "}"))
		if detail == nil || detail.Location == nil || *detail.Location != (service.ToolLocation{}) || detail.Result != "file text" {
			t.Errorf("location %s spoiled the result or did not clear the target: %#v", locations, detail)
		}
	}
}

func TestLargeDetailsSplitBatches(t *testing.T) {
	s := &screen{batches: make(chan outputBatch, 8)}
	value := strings.Repeat("a", service.MaxToolDetailField+10)
	for range 3 {
		s.recordDetail(service.ToolDetail{Kind: "tool", Key: "k", Input: value, Result: value})
	}
	if len(s.batches) != 2 || len(s.details) != 1 || len(s.details[0].Input) != service.MaxToolDetailField || len(s.details[0].Truncated) != 2 {
		t.Fatalf("batches %d, pending %d", len(s.batches), len(s.details))
	}
}

func TestACPWireToolDetailKeepsExplicitNativeFormNames(t *testing.T) {
	for _, tc := range []struct{ name, kind, title, want string }{
		{"ExitPlanMode", "switch_mode", "Approve Plan", "ExitPlanMode"},
		{"ExitPlanMode", "other", "Other tool", ""},
		{"", "switch_mode", "ExitPlanMode", ""},
		{"AskUserQuestion", "other", "Ask questions", "AskUserQuestion"},
		{"request_user_input", "other", "Request input", "request_user_input"},
		{"mcp__repo__AskUserQuestion", "other", "Remote tool", ""},
	} {
		t.Run(tc.title, func(t *testing.T) {
			d := wireToolDetail([]byte(`{"sessionUpdate":"tool_call","toolCallId":"call","name":"` + tc.name +
				`","kind":"` + tc.kind + `","title":"` + tc.title + `"}`))
			if d == nil || d.Name != tc.want || d.Title != tc.title {
				t.Fatalf("wrong wire tool identity: %+v, want name %q", d, tc.want)
			}
		})
	}
}

func TestACPToolNameProjectionRequiresTheSameCall(t *testing.T) {
	detail := &service.ToolDetail{Key: "exact", Kind: "tool", Name: "ExitPlanMode", ToolKind: "switch_mode"}
	for _, tc := range []struct{ id, want string }{{"exact", "ExitPlanMode"}, {"other", "Ordinary title"}} {
		event := service.ConsoleEvent{Kind: "tool_update", ToolID: tc.id, Name: "Ordinary title", Text: "Progress"}
		projectACPToolName(&event, detail)
		if event.Name != tc.want || event.Kind != "tool_update" || event.Text != "Progress" {
			t.Fatalf("unexpected tool event projection: %+v", event)
		}
	}
}

func TestACPToolNameProjectionKeepsRawAndReplayIdentitiesSeparate(t *testing.T) {
	long := strings.Repeat("provider-tool-id-", 32)
	reserved := consoleToolID(long) // A provider can send these same bytes as its raw ID.
	for _, tc := range []struct{ name, raw, other string }{
		{"long", long, reserved},
		{"reserved prefix", reserved, long},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{"sessionUpdate":"tool_call","toolCallId":"` + tc.raw + `","name":"ExitPlanMode","kind":"switch_mode","title":"Review"}`)
			detail := wireToolDetail(raw)
			update := acpprocessor.Decode(raw)
			for _, scenario := range []struct {
				name, id, want string
				replay, linked bool
			}{
				{"live same", tc.raw, "ExitPlanMode", false, false},
				{"live other", tc.other, "Review", false, false},
				{"replay same", consoleToolID(tc.raw), "ExitPlanMode", true, true},
				{"replay other", consoleToolID(tc.other), "Review", true, false},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					event := service.ConsoleEvent{Kind: "tool_call", ToolID: scenario.id, Name: "Review"}
					if scenario.replay {
						if linked := linkReplaySource(&event, &update, "exact-source"); linked != scenario.linked {
							t.Fatalf("replay linked = %t, want %t", linked, scenario.linked)
						}
					} else {
						projectACPToolName(&event, detail)
					}
					if event.Name != scenario.want || event.ToolID != scenario.id {
						t.Fatalf("projection name = %q and key = %q, want %q and %q", event.Name, event.ToolID, scenario.want, scenario.id)
					}
				})
			}
		})
	}
}
