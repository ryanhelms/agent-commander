package provider

import (
	"encoding/base64"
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

const privateSuggestion = "PRIVATE_SUGGESTION_392"

func suggestionObservation(inner string) *model.Observation {
	return &model.Observation{
		Session: &model.SessionRef{HarnessInstance: "harness", SessionId: "root"},
		Cursor:  "suggestion-cursor", SourceCursor: proto.String("suggestion-cursor"), TurnId: "exact-turn",
		Event: &model.Observation_Extension{Extension: &model.Extension{
			Type: runtime.ACPUpdateParamsSource, MediaType: "application/json",
			Data: []byte(`{"sessionId":"root","update":` + inner + `}`),
		}},
	}
}

func TestACPSuggestionLiveSourceRequiresAnExactRetainedOriginal(t *testing.T) {
	const inner = `{"sessionUpdate":"prompt_suggestions_update","suggestions":[{"prompt":[{"type":"text","text":"` + privateSuggestion + `"}]}]}`
	for _, tc := range []struct {
		name     string
		change   func(*model.Observation, *acpSourcePublisher)
		count    int // A negative count means no decoded explicit array.
		fillable bool
	}{
		{name: "exact", count: 1, fillable: true},
		{name: "exact between turns", count: 1, fillable: true, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.TurnId = ""
		}},
		{name: "explicit empty", count: 0, fillable: true, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.GetExtension().Data = suggestionObservation(`{"sessionUpdate":"prompt_suggestions_update","suggestions":[]}`).GetExtension().Data
		}},
		{name: "foreign session", count: 1, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.GetExtension().Data = []byte(strings.Replace(string(obs.GetExtension().Data), `"root"`, `"foreign"`, 1))
		}},
		{name: "missing original cursor", count: 1, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.SourceCursor = nil
		}},
		{name: "different original cursor", count: 1, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.SourceCursor = proto.String("different")
		}},
		{name: "normalized cursor", count: 1, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.Cursor = "invalid\ncursor"
			obs.SourceCursor = proto.String(obs.Cursor)
		}},
		{name: "invalid turn", count: 1, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.TurnId = strings.Repeat("t", 257)
		}},
		{name: "publisher unavailable", count: 1, change: func(_ *model.Observation, p *acpSourcePublisher) {
			p.queue.close()
		}},
		{name: "encoded original omitted", count: 1, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.GetExtension().Data = []byte(strings.Replace(string(obs.GetExtension().Data), privateSuggestion, strings.Repeat(privateSuggestion, service.MaxLiveSourceRecord/len(privateSuggestion)+1), 1))
		}},
		{name: "no suggestions field", count: -1, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.GetExtension().Data = suggestionObservation(`{"sessionUpdate":"prompt_suggestions_update"}`).GetExtension().Data
		}},
		{name: "null suggestions", count: -1, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.GetExtension().Data = suggestionObservation(`{"sessionUpdate":"prompt_suggestions_update","suggestions":null}`).GetExtension().Data
		}},
		{name: "object suggestions", count: -1, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.GetExtension().Data = suggestionObservation(`{"sessionUpdate":"prompt_suggestions_update","suggestions":{}}`).GetExtension().Data
		}},
		{name: "only invalid suggestions", count: -1, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.GetExtension().Data = suggestionObservation(`{"sessionUpdate":"prompt_suggestions_update","suggestions":[null,{}, {"prompt":[]}]}`).GetExtension().Data
		}},
		{name: "mixed valid and invalid suggestions", count: 1, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			updated := strings.Replace(inner, `"suggestions":[`, `"suggestions":[null,`, 1)
			obs.GetExtension().Data = suggestionObservation(updated).GetExtension().Data
		}},
		{name: "wrong media", count: -1, change: func(obs *model.Observation, _ *acpSourcePublisher) {
			obs.GetExtension().Type = "prompt_suggestions_update"
			obs.GetExtension().MediaType = "text/plain"
			obs.GetExtension().Data = []byte(privateSuggestion)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obs := suggestionObservation(inner)
			p := newACPSourcePublisher()
			p.queue.bind(service.NativeSession{HarnessInstance: "harness", SessionID: "root"})
			if tc.change != nil {
				tc.change(obs, p)
			}
			ref := p.captureObservation(t.Context(), obs)
			fallback := ref
			if fallback == nil {
				fallback = acpprocessor.Reference("live", "unrelated-cursor", "acp.update_params", "")
			}
			active := acpExtensionEvent(obs, "live")
			attachACPActivityRef(&active, obs, fallback, obs.GetTurnId())
			for _, event := range []service.ConsoleEvent{active, idleSourcedEvent(obs, fallback), idleSourcedEvent(obs, ref)} {
				raw, err := json.Marshal(event)
				if err != nil || strings.Contains(string(raw), privateSuggestion) ||
					strings.Contains(string(raw), base64.StdEncoding.EncodeToString([]byte(privateSuggestion))) {
					t.Fatalf("public preview contains suggestion text or cannot encode: %v", err)
				}
				if event.ACP == nil || event.ACP.Kind != "prompt_suggestions_update" {
					t.Fatalf("suggestion lost its private projection: %+v", event)
				}
				count := event.ACP.ItemCount
				if tc.count < 0 && count != nil || tc.count >= 0 && (count == nil || *count != tc.count) {
					t.Fatalf("wrong count for %s: %+v", tc.name, event.ACP)
				}
				wantCursor := ""
				if tc.fillable {
					wantCursor = obs.Cursor
				}
				if event.ACP.Cursor != wantCursor || tc.fillable && (event.ACP.Source != "live" || event.ACP.TurnID != obs.TurnId) {
					t.Fatalf("wrong source marker: %+v", event.ACP)
				}
			}
			if tc.fillable || tc.name == "encoded original omitted" {
				update := p.queue.get(nil)
				var retained model.Observation
				if len(update) != 1 || protojson.Unmarshal(update[0].Observation, &retained) != nil {
					t.Fatal("expected one scoped source record")
				}
				if tc.fillable && (!proto.Equal(obs, &retained) || update[0].TurnID != obs.TurnId || update[0].Cursor != obs.Cursor) {
					t.Fatal("the exact original was changed or lost")
				}
				if !tc.fillable && retained.GetExtension().GetType() != "acp.source_omitted" {
					t.Fatal("the fixture did not exercise encoded source omission")
				}
			}
		})
	}
}

func TestACPSuggestionRefCannotSupplyCountOrChangeAddress(t *testing.T) {
	obs := suggestionObservation(`{"sessionUpdate":"prompt_suggestions_update","suggestions":[]}`)
	zero, one := 0, 1
	for _, tc := range []struct {
		name   string
		change func(*acpprocessor.Activity)
	}{
		{name: "wrong cursor", change: func(ref *acpprocessor.Activity) { ref.Cursor = "wrong-cursor" }},
		{name: "wrong turn", change: func(ref *acpprocessor.Activity) { ref.TurnID = "wrong-turn" }},
		{name: "different count", change: func(ref *acpprocessor.Activity) { ref.ItemCount = &one }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := acpprocessor.Reference("live", obs.Cursor, promptSuggestionsKind, "")
			ref.ItemCount, ref.TurnID = &zero, obs.GetTurnId()
			tc.change(ref)
			event := acpExtensionEvent(obs, "live")
			attachACPActivityRef(&event, obs, ref, obs.GetTurnId())
			if event.ACP.Cursor != "" || event.ACP.ItemCount == nil || *event.ACP.ItemCount != 0 {
				t.Fatalf("matched a different suggestion reference: %+v", event.ACP)
			}
		})
	}
}

func TestACPSuggestionsDoNotReplayOrDisturbOrdinaryChildAndGapRows(t *testing.T) {
	const literal = "[ACP prompt_suggestions_update]"
	const inner = `{"sessionUpdate":"prompt_suggestions_update","suggestions":[{"prompt":[{"type":"text","text":"` + privateSuggestion + `"}]}]}`
	bound := suggestionObservation(inner)
	replay := childEvidenceObservation("harness", "root", "replayed-suggestion", runtime.ACPReplaySource, inner)
	wrongMedia := proto.CloneOf(replay)
	wrongMedia.GetExtension().MediaType = "text/plain"
	ordinary := &model.Observation{Event: &model.Observation_Text{Text: &model.TextUpdate{Text: literal}}}
	gap := &model.Observation{SourceCursor: proto.String("unrelated"), Event: &model.Observation_Gap{Gap: &model.HistoryGap{Reason: "real gap"}}}
	const announcement = `{"sessionUpdate":"subagent_update","sessionId":"child","state":{"state":"running"}}`
	child := childEvidenceObservation("harness", "root", "", runtime.ACPUpdateParamsSource, `{"sessionId":"root","update":`+announcement+`}`)
	child.SourceRecord, child.Event = child.GetExtension(), &model.Observation_SessionUpdate{SessionUpdate: &model.SessionUpdate{}}
	rows, err := projectConsoleHistory(func(string) (*model.ReadHistoryResponse, error) {
		return &model.ReadHistoryResponse{Observations: []*model.Observation{ordinary, child, replay, bound, wrongMedia, gap}}, nil
	})
	if err != nil || len(rows) != 3 {
		t.Fatalf("suggestions replayed or displaced another row: %+v, %v", rows, err)
	}
	if rows[0].Text != literal || rows[0].ACP != nil ||
		rows[1].ACP == nil || rows[1].ACP.Child == nil || rows[1].ACP.Cursor != "" ||
		rows[2].Text != "real gap" || rows[2].ACP == nil || rows[2].ACP.Kind != "agentacp.gap" || rows[2].ACP.Cursor != "" {
		t.Fatalf("ordinary text, child boundary or real gap changed: %+v", rows)
	}
}
