package provider

import (
	"slices"
	"strings"
	"testing"

	model "agent-acp.local/sdks/go/model"
	"agentcommander/internal/service"
)

func TestACPPermissionUsesItsOwnToolCallID(t *testing.T) {
	const kind = "acp.permission_request"
	long := strings.Repeat("id", 129)
	for _, tc := range []struct {
		name, kind, data, want string
		v2                     bool
	}{
		{name: "v1 tool", kind: kind, data: `{"toolCall":{"toolCallId":"alpha","title":"ExitPlanMode"}}`, want: "alpha"},
		{name: "v2 subject", kind: kind, data: `{"toolCall":{"toolCallId":"old"},"subject":{"type":"tool_call","toolCall":{"toolCallId":"bravo"}}}`, want: "bravo", v2: true},
		{name: "v2 non-tool subject", kind: kind, data: `{"toolCall":{"toolCallId":"old"},"subject":{"type":"other","toolCall":{"toolCallId":"bravo"}}}`, v2: true},
		{name: "no identity", kind: kind, data: `{"toolCall":{"title":"ExitPlanMode"}}`},
		{name: "malformed", kind: kind, data: `{"toolCall":{"toolCallId":42}}`},
		{name: "other source", kind: "acp.update", data: `{"toolCall":{"toolCallId":"unrelated"}}`},
		{name: "bounded console ID", kind: kind, data: `{"toolCall":{"toolCallId":"` + long + `"}}`, want: consoleToolID(long)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observation := &model.Observation{SourceRecord: &model.Extension{Type: tc.kind, Data: []byte(tc.data)}}
			if got := acpPermissionToolCallID(observation, tc.v2); got != tc.want {
				t.Fatalf("tool call ID = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestACPApprovalToolKeepsOnlyThePlanOfTheBoundRequest(t *testing.T) {
	const tool = `{"toolCallId":"plan-call","kind":"switch_mode","name":"ExitPlanMode","title":"Approve Plan",
		"rawInput":{"plan":"# Release\nReview tests.","planFilePath":"/private/owner-only.plan"}}`
	for _, tc := range []struct {
		name, source, session string
		v2                    bool
		want                  bool
	}{
		{name: "v1", source: `{"sessionId":"session","toolCall":` + tool + `}`, session: "session", want: true},
		{name: "v2", source: `{"sessionId":"session","subject":{"type":"tool_call","toolCall":` + tool + `}}`, session: "session", v2: true, want: true},
		{name: "without binding", source: `{"toolCall":` + tool + `}`, session: "session"},
		{name: "another session", source: `{"sessionId":"other","toolCall":` + tool + `}`, session: "session"},
		{name: "title only", source: `{"sessionId":"session","toolCall":{"toolCallId":"plan-call","title":"ExitPlanMode","kind":"switch_mode"}}`, session: "session"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observation := &model.Observation{
				Session:      &model.SessionRef{HarnessInstance: "stock-claude", SessionId: tc.session},
				Event:        &model.Observation_Input{Input: &model.InputRequest{RequestId: "request"}},
				SourceRecord: &model.Extension{Type: acpPermissionSource, MediaType: "application/json", Data: []byte(tc.source)},
			}
			screen := &screen{}
			recordACPApprovalTool(screen, observation, tc.v2, nil)
			if !tc.want {
				if len(screen.events) != 0 || len(screen.details) != 0 {
					t.Fatalf("unbound request supplied a plan: %+v %+v", screen.events, screen.details)
				}
				return
			}
			if len(screen.events) != 1 || len(screen.details) != 1 || screen.events[0].ToolID != "plan-call" ||
				screen.events[0].Name != "ExitPlanMode" || screen.events[0].Text != "" ||
				screen.details[0].Key != "plan-call" || screen.details[0].Name != "ExitPlanMode" ||
				screen.details[0].Input != `{"plan":"# Release\nReview tests."}` {
				t.Fatalf("wrong plan data or scope: %+v %+v", screen.events, screen.details)
			}
		})
	}
}

func TestACPToolDisplayUsesOnlyTheExactNativeFormIdentity(t *testing.T) {
	for _, tc := range []struct{ name, kind, title, id, want string }{
		{"ExitPlanMode", "switch_mode", "Approve Plan", "call", "ExitPlanMode"},
		{"ExitPlanMode", "other", "Approve Plan", "call", "Approve Plan"},
		{"", "switch_mode", "Approve Plan", "call", "Approve Plan"},
		{"AskUserQuestion", "other", "Ask questions", "call", "AskUserQuestion"},
		{"request_user_input", "other", "Request input", "call", "request_user_input"},
		{"mcp__foo__AskUserQuestion", "other", "Remote tool", "call", "Remote tool"},
		{"ExitPlanMode", "switch_mode", "Approve Plan", "unrelated", "Approve Plan"},
	} {
		t.Run(tc.name+"/"+tc.kind+"/"+tc.id, func(t *testing.T) {
			detail := wireToolDetail([]byte(`{"sessionUpdate":"tool_call","toolCallId":"call",
				"name":"` + tc.name + `","kind":"` + tc.kind + `","title":"` + tc.title + `"}`))
			event := service.ConsoleEvent{Kind: "tool_call", ToolID: tc.id, Name: tc.title}
			projectACPToolName(&event, detail)
			if event.Name != tc.want {
				t.Fatalf("named %q, want %q", event.Name, tc.want)
			}
		})
	}
}

func TestACPPermissionChoicesKeepPortableOfferAndScopedKinds(t *testing.T) {
	// Native order and IDs need not match the labels or kind names. The
	// portable offer is also allowed to omit options withheld by policy.
	source := &model.Extension{Type: acpPermissionSource, Data: []byte(`{"options":[
		{"optionId":"allow-persistent","kind":"allow_always","name":"Always"},
		{"optionId":"reject-persistent","kind":"reject_always","name":"Never"},
		{"optionId":"use-standard","kind":"allow_once","name":"Once"},
		{"optionId":"deny-temporary","kind":"reject_once","name":"Skip"},
		{"optionId":"custom","kind":"vendor_option"},
		{"optionId":"duplicate","kind":"reject_once"},
		{"optionId":"duplicate","kind":"allow_always"},
		{"optionId":"filtered","kind":"allow_always"}
	]}`)}
	offer := []*model.Choice{
		{Id: "deny-temporary", Label: "Skip this request"},
		{Id: "use-standard", Label: "Proceed this time"},
		{Id: "allow-persistent", Label: "Allow future requests"},
		{Id: "reject-persistent", Label: "Reject future requests"},
		{Id: "custom", Label: "Provider-defined action"},
		{Id: "duplicate", Label: "Ambiguous metadata"},
		{Id: "portable-only", Label: "Portable choice"},
	}
	want := []service.QuestionChoice{
		{ID: "deny-temporary", Label: "Skip this request", Kind: "reject_once"},
		{ID: "use-standard", Label: "Proceed this time", Kind: "allow_once"},
		{ID: "allow-persistent", Label: "Allow future requests", Kind: "allow_always"},
		{ID: "reject-persistent", Label: "Reject future requests", Kind: "reject_always"},
		{ID: "custom", Label: "Provider-defined action"},
		{ID: "duplicate", Label: "Ambiguous metadata"},
		{ID: "portable-only", Label: "Portable choice"},
	}
	input := &model.Observation_Input{Input: &model.InputRequest{Choices: offer}}
	observation := &model.Observation{Event: input, SourceRecord: source}
	if got := acpPermissionChoices(observation); !slices.Equal(got, want) {
		t.Fatalf("choices = %+v, want %+v", got, want)
	}

	observation.Event = &model.Observation_Input{Input: &model.InputRequest{Choices: offer[:2]}}
	if got := acpPermissionChoices(observation); !slices.Equal(got, want[:2]) {
		t.Fatalf("filtered choices = %+v, want %+v", got, want[:2])
	}

	for _, tc := range []struct {
		name   string
		source *model.Extension
	}{
		{name: "omitted"},
		{name: "unrelated", source: &model.Extension{Type: "acp.update", Data: source.Data}},
		{name: "malformed", source: &model.Extension{Type: acpPermissionSource, Data: []byte(`{"options":false}`)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observation := &model.Observation{Event: input, SourceRecord: tc.source}
			got := acpPermissionChoices(observation)
			if len(got) != len(want) {
				t.Fatalf("choice count = %d, want %d", len(got), len(want))
			}
			for i, choice := range got {
				if choice.ID != want[i].ID || choice.Label != want[i].Label || choice.Kind != "" {
					t.Errorf("choice %d = %+v, want unchanged ID and label without kind", i, choice)
				}
			}
		})
	}
}
