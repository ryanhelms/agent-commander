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
