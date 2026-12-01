package provider

import (
	"encoding/json"
	"strings"
	"testing"

	model "agent-acp.local/sdks/go/model"
	"agent-acp.local/sdks/go/runtime"
	"agentcommander/internal/acpprocessor"
	"agentcommander/internal/service"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestScopedChildAndCompactionPreviewsKeepOriginalsPrivate(t *testing.T) {
	for _, fixture := range []struct {
		kind, original, visible string
	}{
		{runtime.ACPChildUpdateSource, `{"sessionId":"private-child-id","update":{"private":"private marker"}}`, "Provider child session activity"},
		{runtime.ACPChildPermissionSource, `{"title":"private marker","options":[{"optionId":"approved"}]}`, "Provider child permission declined"},
		{runtime.ACPCompactionStateSource, `{"compactionId":"private-id","status":"completed","summary":[{"type":"text","text":"private marker"}]}`, "Provider context compaction completed"},
	} {
		obs := &model.Observation{
			Session: &model.SessionRef{SessionId: "root"}, Cursor: "cursor", SourceCursor: proto.String("cursor"),
			Event: &model.Observation_Extension{Extension: &model.Extension{Type: fixture.kind, MediaType: "application/json", Data: []byte(fixture.original)}},
		}
		event := acpExtensionEvent(obs, "live")
		idle := idleSourcedEvent(obs, acpprocessor.Reference("live", obs.Cursor, "source", ""))
		for _, preview := range []service.ConsoleEvent{event, idle} {
			if preview.Kind != "output" || !strings.HasPrefix(preview.Text, fixture.visible) ||
				strings.Contains(preview.Text, "private") || preview.ACP.Cursor != obs.Cursor {
				t.Fatalf("preview leaked or lost its source: %+v", preview)
			}
		}
		if fixture.kind == runtime.ACPCompactionStateSource {
			replacement := proto.Clone(obs).(*model.Observation)
			replacement.GetExtension().Data = []byte(`{"compactionId":"private-id","status":"in_progress"}`)
			first := acpExtensionEvent(replacement, "live")
			if first.ACP.MessageID == "" || first.ACP.MessageID != event.ACP.MessageID || first.ACP.MessageOp != "replace" || event.ACP.MessageOp != "replace" {
				t.Fatal("a compaction update moved away from its original activity")
			}
		}
	}
}

func TestLiveWireRetentionAccountsForEnvelopeAndOriginalIndependently(t *testing.T) {
	peerError := []byte(`{"code":-32603,"vendor":"original"}`)
	for _, tc := range []struct {
		name, extras string
		payload      []byte
		omitPayload  bool
	}{
		{"large envelope", strings.Repeat("x", 1200), peerError, false},
		{"large payload", `{"peer":1}`, []byte(strings.Repeat("x", 1200)), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obs := &model.Observation{Session: &model.SessionRef{SessionId: "s"}, Cursor: "c", TurnId: "turn",
				SourceCursor: proto.String("c"), SourceRecord: &model.Extension{Type: "acp.prompt_error", MediaType: "application/json", Data: tc.payload},
				Event: &model.Observation_TurnEnded{TurnEnded: &model.TurnEnded{Reason: "failed"}},
				WireProvenance: &model.WireProvenance{Method: "session/prompt", IdJson: proto.String("2e+0"),
					Kind: model.WireMessageKind_WIRE_MESSAGE_KIND_ERROR, AdditionalFieldsJson: tc.extras}}
			raw, retained, err := encodeLiveObservation(obs, 1024)
			var got model.Observation
			if err != nil || retained == tc.omitPayload || len(raw) > 1024 || protojson.Unmarshal(raw, &got) != nil || got.WireProvenance.GetIdJson() != "2e+0" {
				t.Fatalf("lost selected peer identity under retention limit: %v %s", err, raw)
			}
			if tc.omitPayload {
				if got.WireProvenance.AdditionalFieldsJson != tc.extras || got.SourceRecord.GetType() != "acp.source_omitted" || !strings.Contains(string(got.SourceRecord.Data), `"byteCount":1200`) {
					t.Fatalf("missing payload omission or wire extras: %s", raw)
				}
			} else if got.WireProvenance.OmittedAdditionalFieldsBytes != uint64(len(tc.extras)) || string(got.GetSourceRecord().GetData()) != string(peerError) {
				t.Fatalf("lost peer error or envelope byte count: %s", raw)
			}
			if obs.WireProvenance.AdditionalFieldsJson != tc.extras || obs.SourceRecord.Type != "acp.prompt_error" {
				t.Fatal("encoding mutated the SDK observation")
			}
		})
	}
}

func TestPermissionSourceIsPassiveAndKeepsItsNativeCursor(t *testing.T) {
	p := newACPSourcePublisher()
	obs := &model.Observation{
		Session: &model.SessionRef{HarnessInstance: "adapter", SessionId: "selected"},
		Cursor:  "c1", TurnId: "turn", SourceCursor: proto.String("c1"),
		Event: &model.Observation_Extension{Extension: &model.Extension{
			Type: "acp.permission_request", MediaType: "application/json", Data: []byte(`{"options":[{"kind":"allow_always"}],"toolCall":{"rawInput":"private-path"}}`),
		}},
	}
	ref := p.captureObservation(t.Context(), obs)
	update := p.queue.get(nil)[0]
	var original model.Observation
	if ref == nil || ref.Cursor != obs.Cursor || ref.TurnID != obs.TurnId || ref.Kind != obs.GetExtension().Type ||
		update.Kind != service.LiveSourcedObservationKind || len(update.Body) != 0 || protojson.Unmarshal(update.Observation, &original) != nil ||
		!proto.Equal(obs, &original) {
		t.Fatalf("passive permission did not preserve its sourced SDK observation")
	}
	preview := acpExtensionEvent(obs, "live")
	if preview.Kind != "output" || strings.Contains(preview.Text, "private-path") || strings.Contains(preview.Text, "allow_always") {
		t.Fatal("unavailable choice or private arguments escaped into the global preview")
	}
}

func TestACPSourceDescriptorsAndHistory(t *testing.T) {
	ref := &model.SessionRef{HarnessInstance: "local-fixture", SessionId: "s"}
	p := newACPSourcePublisher()
	for _, raw := range []string{
		`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello\n"}}`,
		`{"content":{"text":"hello","type":"text"},"sessionUpdate":"agent_message_chunk"}`,
	} {
		p.capture(runtime.ACPUpdate{Session: ref, TurnID: "t", Cursor: "1", Body: json.RawMessage(raw)})
		if n := p.queue.count; n != 0 {
			t.Fatalf("ordinary text entered supplemental source: %d", n)
		}
	}
	for i, raw := range []string{
		`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello","extra":"private"}}`,
		`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello"},"messageId":"m"}`,
		`{"sessionUpdate":"tool_call","name":"read_file","title":"Display name","toolCallId":"tool1","rawInput":{"key":"private"}}`,
	} {
		p.capture(runtime.ACPUpdate{Session: ref, TurnID: "t", Cursor: "2", Body: json.RawMessage(raw)})
		original := p.queue.get(nil)[0]
		desc := p.take("2")
		if string(original.Body) != raw || desc == nil || desc.Cursor != "2" || desc.TurnID != "t" || i == 1 && desc.MessageID != "m" {
			t.Fatalf("source link %+v", desc)
		}
		if p.take("2") != nil {
			t.Fatal("reference consumed twice")
		}
		b, _ := json.Marshal(desc)
		if strings.Contains(string(b), "private") {
			t.Fatalf("scoped payload entered descriptor: %s", b)
		}
	}
	tool := acpprocessor.Decode([]byte(`{"sessionUpdate":"tool_call_update","toolCallId":"tool1","content":[]}`))
	prior := service.ConsoleEvent{Kind: "tool_result", ToolID: "tool1"}
	if !linkReplaySource(&prior, &tool, "original-cursor") || prior.ACP.Cursor != "original-cursor" {
		t.Fatal(prior)
	}
	prior.ToolID = "different-tool"
	if linkReplaySource(&prior, &tool, "wrong") {
		t.Fatal("matched unrelated source")
	}
}

func TestACPActivityProjection(t *testing.T) {
	raw := []byte(`{"sessionUpdate":"usage_update","used":13,"size":50,"_meta":{"fixture":"secret"}}`)
	obs := &model.Observation{Cursor: "from-sdk", Event: &model.Observation_Extension{Extension: &model.Extension{Type: "usage_update", MediaType: "application/json", Data: raw}}}
	for _, source := range []string{"live", "provider"} {
		got := acpExtensionEvent(obs, source)
		if got.Kind != "output" || got.ACP == nil || got.ACP.Source != source || got.ACP.Usage.Used != 13 || got.ACP.Cursor != "from-sdk" || !strings.Contains(got.Text, "13 / 50") || strings.Contains(got.Text, "secret") {
			t.Fatal(got)
		}
	}
}

func TestACPSessionMessageKeepsExactScopedUpdates(t *testing.T) {
	session := &model.SessionRef{HarnessInstance: "fixture", SessionId: "enclosing-session"}
	publisher := newACPSourcePublisher()
	fixtures := []struct{ cursor, turn, kind, id, update, preview string }{
		{"epoch.1", "turn", "session_message", "alpha", `"senderSessionId":"private-sender","content":[{"type":"text","text":"private-snapshot"}]`, "[ACP session_message]"},
		{"epoch.2", "turn", "session_message", "beta", `"content":[{"type":"text","text":"private-beta"}]`, "[ACP session_message]"},
		{"epoch.3", "turn", "session_message_chunk", "alpha", `"content":{"type":"text","text":" appended"}`, "[ACP session_message_chunk]  appended"},
		{"epoch.4", "turn", "session_message", "beta", `"senderSessionId":null,"content":[]`, "[ACP session_message]"},
		{"epoch.5", "", "session_message", "alpha", `"content":null`, "[ACP session_message]"},
		{"epoch.6", "", "session_message", "alpha", "", "[ACP session_message]"},
	}
	for _, fixture := range fixtures {
		inner := `{"sessionUpdate":"` + fixture.kind + `","messageId":"` + fixture.id + `"`
		if fixture.update != "" {
			inner += "," + fixture.update
		}
		inner += "}"
		original := `{"sessionId":"enclosing-session","update":` + inner + `}`
		obs := &model.Observation{Session: session, Cursor: fixture.cursor, TurnId: fixture.turn,
			SourceCursor: proto.String(fixture.cursor),
			SourceRecord: &model.Extension{Type: runtime.ACPUpdateParamsSource, MediaType: "application/json", Data: []byte(original)}}
		ref := publisher.captureObservation(t.Context(), obs)
		if ref == nil || !ref.Valid() || ref.Kind != fixture.kind || ref.MessageID != fixture.id || ref.Source != "live" ||
			ref.Cursor != fixture.cursor || ref.TurnID != fixture.turn {
			t.Fatalf("wrong projected source for %s: %+v", fixture.cursor, ref)
		}
		decoded := acpprocessor.Decode([]byte(inner))
		event := acpActivityEvent(&decoded, ref.Source, ref.Cursor)
		if event.Kind != "output" || event.Text != fixture.preview {
			t.Fatalf("changed Console preview for %s: %q", fixture.cursor, event.Text)
		}
		batch := publisher.queue.get(nil)
		if len(batch) != 1 || batch[0].Kind != service.LiveSourcedObservationKind || batch[0].Cursor != fixture.cursor ||
			batch[0].TurnID != fixture.turn || batch[0].Session != (service.NativeSession{HarnessInstance: "fixture", SessionID: "enclosing-session"}) {
			t.Fatalf("wrong scoped history update for %s: %+v", fixture.cursor, batch)
		}
		var retained model.Observation
		if err := protojson.Unmarshal(batch[0].Observation, &retained); err != nil ||
			!proto.Equal(&retained, obs) || string(retained.GetSourceRecord().GetData()) != original {
			t.Fatalf("lost incremental fields in %s: %v, %s", fixture.cursor, err, batch[0].Observation)
		}
		// Peers that use the SDK's wire callback keep the inner update at the same cursor.
		publisher.capture(runtime.ACPUpdate{Session: session, Cursor: fixture.cursor, TurnID: fixture.turn, Body: json.RawMessage(inner)})
		wire := publisher.queue.get(nil)
		if len(wire) != 1 || wire[0].Session != batch[0].Session || wire[0].Cursor != fixture.cursor ||
			wire[0].TurnID != fixture.turn || string(wire[0].Body) != inner {
			t.Fatalf("lost wire callback fields in %s: %+v", fixture.cursor, wire)
		}
	}
}

func TestACPPlanUpdateProjectsScopedIdentityAndKeepsExactItemsPrivate(t *testing.T) {
	const items = `[{"content":"private initial item","priority":"high","status":"pending","futureField":42}]`
	const replacement = `[{"content":"private replacement","priority":"low","status":"completed"}]`
	const alpha = "private-alpha-id"
	const beta = "private-beta-id"
	const session = "private-session"
	update := func(id, entries string) string {
		return `{"sessionUpdate":"plan_update","plan":{"type":"items","planId":"` + id + `","entries":` + entries + `}}`
	}
	observation := func(raw string) *model.Observation {
		return &model.Observation{
			Session: &model.SessionRef{HarnessInstance: "fixture", SessionId: session}, Cursor: "record",
			Event: &model.Observation_Extension{Extension: &model.Extension{
				Type: "acp.session_update", MediaType: "application/json", Data: []byte(raw),
			}},
		}
	}
	first := observation(update(alpha, items))
	final := observation(update(alpha, replacement))
	final.Cursor = "another-record"
	removed := observation(`{"sessionUpdate":"plan_removed","planId":"` + alpha + `"}`)
	other := observation(update(beta, items))
	otherSession := observation(update(alpha, items))
	otherSession.Session.SessionId = "other-session"
	otherHarness := observation(update(alpha, items))
	otherHarness.Session.HarnessInstance = "other-fixture"

	project := func(obs *model.Observation) *acpprocessor.Activity {
		t.Helper()
		ev := acpExtensionEvent(obs, "live")
		raw, err := json.Marshal(ev)
		if err != nil || strings.Contains(string(raw), "private") || ev.ACP == nil || !ev.ACP.Valid() ||
			ev.Text != "[ACP "+ev.ACP.Kind+"]" || ev.ACP.MessageID != "" || ev.ACP.MessageOp != "" {
			t.Fatalf("invalid or disclosing projection: %s (%v)", raw, err)
		}
		return ev.ACP
	}
	initialActivity := project(first)
	identity := initialActivity.PlanIdentity
	if len(identity) != 64 || identity != project(final).PlanIdentity || identity != project(removed).PlanIdentity ||
		identity == project(other).PlanIdentity || identity == project(otherSession).PlanIdentity || identity == project(otherHarness).PlanIdentity {
		t.Fatal("plan events were not associated by plan ID within the bound session")
	}
	if d := planDetail(first, initialActivity); d == nil || string(d.Plan) != items {
		t.Fatalf("initial scoped snapshot = %+v", d)
	}
	if d := planDetail(final, project(final)); d == nil || string(d.Plan) != replacement {
		t.Fatalf("replacement scoped snapshot = %+v", d)
	}
	if planDetail(removed, project(removed)) != nil || planDetail(other, initialActivity) != nil {
		t.Fatal("a removal or mismatched plan borrowed an item snapshot")
	}
	if idle := idleSourcedEvent(first, acpprocessor.Reference("live", first.Cursor, "source", "")); idle.ACP.PlanIdentity != identity {
		t.Fatal("idle observation lost the bound plan identity")
	}
	for _, raw := range []string{update(alpha, "null"), update(alpha, "{}"),
		`{"sessionUpdate":"plan_update","plan":{"type":"items","planId":"` + alpha + `"}}`,
		`{"sessionUpdate":"plan_update","plan":{"type":"markdown","planId":"` + alpha + `","content":"private markdown"}}`,
	} {
		withoutEntries := observation(raw)
		activity := project(withoutEntries)
		if activity.PlanIdentity != identity || planDetail(withoutEntries, activity) != nil {
			t.Fatal("a plan with no supplied item list gained an item snapshot")
		}
	}
	for _, obs := range []*model.Observation{observation(update("", items)), observation(update("  ", items)), observation(update(`bad\nID`, items))} {
		if project(obs).PlanIdentity != "" {
			t.Fatal("invalid plan ID gained a projection identity")
		}
	}
	wrapped := observation(update(alpha, items))
	wrapped.SourceRecord = &model.Extension{
		Type: runtime.ACPUpdateParamsSource, MediaType: "application/json",
		Data: []byte(`{"sessionId":"` + session + `","update":` + update(alpha, items) + `}`),
	}
	if project(wrapped).PlanIdentity != identity {
		t.Fatal("a matching source wrapper lost the plan identity")
	}
	wrapped.Session.SessionId = "different-session"
	if activity := project(wrapped); activity.PlanIdentity != "" || planDetail(wrapped, activity) != nil {
		t.Fatal("an original bound to another session contributed a plan fact")
	}
}

func TestACPIdleContentUsesSpeakerAndScopedMedia(t *testing.T) {
	for _, tc := range []struct{ raw, kind, text string }{
		{`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"retained"}}`, "user", "retained"},
		{`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"retained"}}`, "text", "retained"},
		{`{"sessionUpdate":"agent_message_chunk","content":{"type":"resource_link","uri":"fixture://plan","name":"Plan"}}`, "output", "[ACP resource_link] fixture://plan"},
		{`{"sessionUpdate":"agent_message_chunk","content":{"type":"image","mimeType":"image/png","data":"AA==","uri":"data:image/png;base64,AA=="}}`, "output", "[ACP image] image/png"},
	} {
		u := acpprocessor.Decode([]byte(tc.raw))
		event := acpActivityEvent(&u, "live", "cursor")
		if event.Kind != tc.kind || event.Text != tc.text {
			t.Fatalf("%s: %+v", tc.raw, event)
		}
	}
}

func TestCommanderInputStaysScopedToTheActiveACPTool(t *testing.T) {
	const id = "q-0123456789abcdef0123456789abcdef"
	const update = `{"sessionUpdate":"tool_call_update","toolCallId":"poll","rawInput":{"request_id":"` + id + `","other":"private original field"}}`
	const want = `{"request_id":"` + id + `"}`
	call := consoleTool(&model.ToolActivity{CallId: "poll", Name: "commander: commander_wait", Phase: "pending"})
	active := make(map[string]string)
	projectACPToolInput(&call, nil, active)
	if call.Kind != "tool_call" || call.CommanderInput != "" {
		t.Fatalf("unexpected initial activity: %+v", call)
	}

	p := newACPSourcePublisher()
	p.capture(runtime.ACPUpdate{Session: &model.SessionRef{HarnessInstance: "fixture", SessionId: "s"},
		TurnID: "t", Cursor: "cursor", Body: json.RawMessage(update)})
	wire := p.takeWire("cursor")
	if wire.Activity == nil || wire.detail == nil || !strings.Contains(wire.detail.Input, "private original field") {
		t.Fatalf("wire values were not retained for local detail: %+v", wire)
	}
	if p.takeWire("cursor").Activity != nil {
		t.Fatal("wire reference was consumed twice")
	}

	obs := &model.Observation{
		Session:      &model.SessionRef{SessionId: "s"},
		SourceRecord: &model.Extension{Type: runtime.ACPUpdateParamsSource, Data: []byte(`{"sessionId":"s","update":` + update + `}`)},
		Event:        &model.Observation_Tool{Tool: &model.ToolActivity{CallId: "poll"}},
	}
	for _, detail := range []*service.ToolDetail{wire.detail, observedToolDetail(obs)} {
		event := consoleTool(obs.GetTool())
		projectACPToolInput(&event, detail, active)
		if event.Kind != "tool_update" || event.Name != call.Name || event.CommanderInput != want {
			t.Fatalf("untitled update did not project only its active request ID: %+v", event)
		}
	}

	unrelatedCall := consoleTool(&model.ToolActivity{CallId: "other", Name: "mcp__other__commander_wait", Phase: "pending"})
	projectACPToolInput(&unrelatedCall, nil, active)
	wrongTool := consoleTool(&model.ToolActivity{CallId: "other"})
	projectACPToolInput(&wrongTool, wire.detail, active)
	if wrongTool.CommanderInput != "" {
		t.Fatal("another call contributed its input")
	}
	obs.Session.SessionId = "other"
	if observedToolDetail(obs) != nil {
		t.Fatal("a record bound to another session contributed tool detail")
	}

	result := consoleTool(&model.ToolActivity{CallId: "poll", Phase: "completed"})
	projectACPToolInput(&result, nil, active)
	late := consoleTool(obs.GetTool())
	projectACPToolInput(&late, wire.detail, active)
	if late.CommanderInput != "" {
		t.Fatal("a closed call contributed its input")
	}
}

func TestACPNoticePreviewKeepsItsTitleAndSeverity(t *testing.T) {
	raw := []byte(`{"sessionUpdate":"notice","title":"Check the worktree","severity":"warning","description":"Scoped detail"}`)
	obs := &model.Observation{Cursor: "notice-cursor", Event: &model.Observation_Extension{Extension: &model.Extension{
		Type: "acp.session_update", MediaType: "application/json", Data: raw,
	}}}
	for _, source := range []string{"live", "provider"} {
		got := acpExtensionEvent(obs, source)
		if got.Kind != "output" || got.Text != "[ACP notice] Check the worktree" || got.ACP == nil ||
			got.ACP.NoticeSeverity != "warning" || got.ACP.Source != source || got.ACP.Cursor != obs.Cursor || !got.ACP.Valid() {
			t.Fatalf("unexpected %s notice preview: %+v", source, got)
		}
	}
}

func childEvidenceObservation(harness, root, cursor, kind, raw string) *model.Observation {
	return &model.Observation{
		Session: &model.SessionRef{HarnessInstance: harness, SessionId: root},
		Cursor:  cursor, TurnId: "turn",
		Event: &model.Observation_Extension{Extension: &model.Extension{
			Type: kind, MediaType: "application/json", Data: []byte(raw),
		}},
	}
}

func TestACPChildActivityCorrelatesExactScopedEvidence(t *testing.T) {
	const harness, root, child = "private-harness", "private-root", "private-child"
	const announcement = `{"sessionUpdate":"subagent_update","sessionId":"private-child","title":"private title","state":{"state":"running"}}`
	announce := func(harness, root, child string) *model.Observation {
		record := `{"sessionId":"` + root + `","update":` + strings.Replace(announcement, "private-child", child, 1) + `}`
		obs := childEvidenceObservation(harness, root, "announcement", runtime.ACPUpdateParamsSource, record)
		obs.SourceCursor = proto.String(obs.Cursor)
		return obs
	}
	first := announce(harness, root, child)
	publisher := newACPSourcePublisher()
	ref := publisher.captureObservation(t.Context(), first)
	if ref == nil {
		t.Fatal("original announcement was not captured")
	}
	event := idleSourcedEvent(first, ref)
	if event.ACP == nil || !event.ACP.Valid() || event.ACP.Cursor != first.Cursor || event.ACP.TurnID != first.TurnId ||
		event.ACP.Child == nil || event.ACP.Child.State != "running" {
		t.Fatalf("idle live announcement did not preserve the child and its source: %+v", event.ACP)
	}
	records := publisher.queue.get(nil)
	var retained model.Observation
	if len(records) != 1 || protojson.Unmarshal(records[0].Observation, &retained) != nil || !proto.Equal(first, &retained) {
		t.Fatal("live original was changed or lost")
	}
	identity := event.ACP.Child.ID
	for _, obs := range []*model.Observation{
		announce("another-harness", root, child),
		announce(harness, "another-root", child),
		announce(harness, root, "private-child "),
		announce(harness, root, "Private-child"),
	} {
		other := acpExtensionEvent(obs, "live").ACP.Child
		if other == nil || other.ID == identity {
			t.Fatal("distinct harness, root, or exact child ID reused the same identity")
		}
	}
	for _, fixture := range []struct {
		name, kind, raw, state string
	}{
		{"root announcement", runtime.ACPUpdateParamsSource, string(first.GetExtension().Data), "running"},
		{"direct root original", "subagent_update", announcement, "running"},
		{"descendant announcement", runtime.ACPChildUpdateSource, `{"sessionId":"private-parent","update":` + announcement + `}`, "running"},
		{"requires action", runtime.ACPChildUpdateSource, `{"sessionId":"private-child","update":{"sessionUpdate":"state_update","state":"requires_action"}}`, "needs_action"},
		{"completed", runtime.ACPChildUpdateSource, `{"sessionId":"private-child","update":{"sessionUpdate":"state_update","state":"idle","stopReason":"end_turn"}}`, "completed"},
		{"failed", runtime.ACPChildUpdateSource, `{"sessionId":"private-child","update":{"sessionUpdate":"state_update","state":"idle","stopReason":"error","error":{"message":"private error"}}}`, "failed"},
		{"stopped", runtime.ACPChildUpdateSource, `{"sessionId":"private-child","update":{"sessionUpdate":"state_update","state":"idle","stopReason":"cancelled"}}`, "stopped"},
		{"idle", runtime.ACPChildUpdateSource, `{"sessionId":"private-child","update":{"sessionUpdate":"state_update","state":"idle"}}`, "idle"},
		{"future state", runtime.ACPChildUpdateSource, `{"sessionId":"private-child","update":{"sessionUpdate":"state_update","state":"private-future-state"}}`, "unknown"},
		{"future stop reason", runtime.ACPChildUpdateSource, `{"sessionId":"private-child","update":{"sessionUpdate":"state_update","state":"idle","stopReason":"private-future-reason"}}`, "unknown"},
		{"blocked refusal", runtime.ACPChildPermissionSource, `{"sessionId":"private-child","toolCall":{"title":"private title"}}`, "blocked"},
		{"omitted state", "subagent_update", `{"sessionUpdate":"subagent_update","sessionId":"private-child","title":"private title"}`, ""},
		{"cleared state", "subagent_update", `{"sessionUpdate":"subagent_update","sessionId":"private-child","state":null}`, "unset"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			for _, source := range []string{"live", "provider"} {
				obs := childEvidenceObservation(harness, root, "record", fixture.kind, fixture.raw)
				event := acpExtensionEvent(obs, source)
				if event.ACP == nil || !event.ACP.Valid() || event.ACP.Child == nil || event.ACP.Child.ID != identity || event.ACP.Child.State != fixture.state {
					t.Fatalf("%s activity = %+v", source, event.ACP)
				}
				public, err := json.Marshal(event)
				if err != nil || strings.Contains(string(public), "private") {
					t.Fatalf("child source material reached shared %s preview: %s, %v", source, public, err)
				}
			}
		})
	}
}

func TestACPChildActivityRejectsMalformedAndUnrelatedEvidence(t *testing.T) {
	const announcement = `{"sessionUpdate":"subagent_update","sessionId":"private-child","title":"private title"}`
	for _, fixture := range []struct {
		name, kind, raw string
	}{
		{"other root", runtime.ACPUpdateParamsSource, `{"sessionId":"other-root","update":` + announcement + `}`},
		{"duplicate root", runtime.ACPUpdateParamsSource, `{"sessionId":"other-root","sessionId":"root","update":` + announcement + `}`},
		{"duplicate child", "subagent_update", `{"sessionUpdate":"subagent_update","sessionId":"other-child","sessionId":"private-child"}`},
		{"root announces itself", "subagent_update", `{"sessionUpdate":"subagent_update","sessionId":"root"}`},
		{"missing child", "subagent_update", `{"sessionUpdate":"subagent_update","title":"private title"}`},
		{"bad announcement state", "subagent_update", `{"sessionUpdate":"subagent_update","sessionId":"private-child","state":42}`},
		{"wrong announcement discriminator", "subagent_update", `{"sessionUpdate":"wrong","sessionId":"private-child","title":"private title"}`},
		{"root state", runtime.ACPChildUpdateSource, `{"sessionId":"root","update":{"sessionUpdate":"state_update","state":"running"}}`},
		{"missing state", runtime.ACPChildUpdateSource, `{"sessionId":"private-child","update":{"sessionUpdate":"state_update"}}`},
		{"ambiguous state", runtime.ACPChildUpdateSource, `{"sessionId":"private-child","update":{"sessionUpdate":"state_update","state":"idle","state":"running"}}`},
		{"malformed stop reason", runtime.ACPChildUpdateSource, `{"sessionId":"private-child","update":{"sessionUpdate":"state_update","state":"idle","stopReason":42}}`},
		{"child transcript", runtime.ACPChildUpdateSource, `{"sessionId":"private-child","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"private title"}}}`},
		{"child announces itself", runtime.ACPChildUpdateSource, `{"sessionId":"private-child","update":` + announcement + `}`},
		{"root refusal", runtime.ACPChildPermissionSource, `{"sessionId":"root","toolCall":{"title":"private title"}}`},
		{"ambiguous refusal", runtime.ACPChildPermissionSource, `{"sessionId":"root","sessionId":"private-child"}`},
		{"malformed refusal", runtime.ACPChildPermissionSource, `{"sessionId":"private-child",`},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			obs := childEvidenceObservation("harness", "root", "record", fixture.kind, fixture.raw)
			for _, source := range []string{"live", "provider"} {
				event := acpExtensionEvent(obs, source)
				if event.ACP == nil || !event.ACP.Valid() || event.ACP.Child != nil || event.ACP.Cursor != "record" {
					t.Fatalf("%s accepted an invalid child claim or lost the source: %+v", source, event.ACP)
				}
				if strings.Contains(event.Text, "private") {
					t.Fatalf("invalid child evidence reached preview: %s", event.Text)
				}
			}
		})
	}
}
