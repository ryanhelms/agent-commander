package provider

import (
	"crypto/sha256"
	"fmt"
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
	const session = "bound-session"
	const options = `{"sessionId":"bound-session","options":[
		{"optionId":"same","kind":"allow_once","name":"native label"},
		{"optionId":"skip","kind":"reject_once"},
		{"optionId":"persistent","kind":"allow_always"},
		{"optionId":"never","kind":"reject_always"},
		{"optionId":"unknown","kind":"vendor_kind"},
		{"optionId":"duplicate","kind":"reject_once"},
		{"optionId":"duplicate","kind":"allow_always"},
		{"optionId":"filtered","kind":"allow_always"}
	]}`
	request := &model.InputRequest{RequestId: "portable-request", Choices: []*model.Choice{
		{Id: "skip", Label: "Skip this request"},
		{Id: "same", Label: "Proceed this time"},
		{Id: "persistent", Label: "Allow future requests"},
		{Id: "never", Label: "Reject future requests"},
		{Id: "unknown", Label: "Provider-defined action"},
		{Id: "duplicate", Label: "Ambiguous metadata"},
		{Id: "portable-only", Label: "Portable choice"},
	}}
	want := []service.QuestionChoice{
		{ID: "skip", Label: "Skip this request", Kind: "reject_once"},
		{ID: "same", Label: "Proceed this time", Kind: "allow_once"},
		{ID: "persistent", Label: "Allow future requests", Kind: "allow_always"},
		{ID: "never", Label: "Reject future requests", Kind: "reject_always"},
		{ID: "unknown", Label: "Provider-defined action"},
		{ID: "duplicate", Label: "Ambiguous metadata"},
		{ID: "portable-only", Label: "Portable choice"},
	}
	source := func(kind, data string) *model.Extension {
		return &model.Extension{Type: kind, MediaType: "application/json", Data: []byte(data)}
	}
	observation := &model.Observation{
		Session:      &model.SessionRef{SessionId: session},
		Event:        &model.Observation_Input{Input: request},
		SourceRecord: source(acpPermissionSource, options),
	}
	if got := acpPermissionChoices(observation); !slices.Equal(got, want) {
		t.Fatalf("choices = %+v, want %+v", got, want)
	}

	// A later request can reuse option IDs with different semantics.
	request.RequestId = "another-request"
	observation.SourceRecord = source(acpPermissionSource, `{"sessionId":"bound-session","options":[{"optionId":"same","kind":"reject_once"}]}`)
	if got := acpPermissionChoices(observation); got[1].Kind != "reject_once" || request.GetRequestId() != "another-request" {
		t.Fatalf("choice did not come from the exact portable request: %+v", got)
	}

	for _, tc := range []struct {
		name   string
		source *model.Extension
	}{
		{name: "omitted"},
		{name: "unrelated source", source: source("acp.update", options)},
		{name: "foreign session", source: source(acpPermissionSource, strings.Replace(options, session, "other-session", 1))},
		{name: "malformed", source: source(acpPermissionSource, `{"sessionId":"bound-session","options":false}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observation.SourceRecord = tc.source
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

func TestACPApprovalToolKeepsOnlyExactPendingPlanEvidence(t *testing.T) {
	const tool = `{"toolCallId":"plan-call","name":"ExitPlanMode","kind":"switch_mode","rawInput":
		{"plan":"# Test the change\nRun the focused suite.","planFilePath":"/private/owner-only.plan","secret":"private"}}`
	const expected = `{"plan":"# Test the change\nRun the focused suite."}`
	longID := strings.Repeat("provider-tool-id-", 512)
	longTool := strings.Replace(tool, "plan-call", longID, 1)
	normalizedLongID := fmt.Sprintf("commander-sha256:%x", sha256.Sum256([]byte(longID)))
	wrongLongID := fmt.Sprintf("commander-sha256:%x", sha256.Sum256([]byte(longID+"other")))
	cases := []struct {
		name, session, sourceType, tool, questionTool, questionState, wantName, wantInput, wantToolID string
		v2                                                                                            bool
	}{
		{name: "v1 exact", tool: tool, wantName: "ExitPlanMode", wantInput: expected},
		{name: "v2 exact subject ignores v1 payload", tool: tool, v2: true, wantName: "ExitPlanMode", wantInput: expected},
		{name: "v1 exact long ID", tool: longTool, questionTool: normalizedLongID, wantName: "ExitPlanMode", wantInput: expected, wantToolID: normalizedLongID},
		{name: "v2 exact long ID", tool: longTool, v2: true, questionTool: normalizedLongID, wantName: "ExitPlanMode", wantInput: expected, wantToolID: normalizedLongID},
		{name: "v1 wrong long ID", tool: longTool, questionTool: wrongLongID},
		{name: "v2 wrong long ID", tool: longTool, v2: true, questionTool: wrongLongID},
		{name: "whitespace ID", tool: strings.Replace(tool, "plan-call", " ", 1), questionTool: " "},
		{name: "control character in ID", tool: strings.Replace(tool, "plan-call", `plan\ncall`, 1), questionTool: "plan\ncall"},
		{name: "foreign session", session: "other", tool: tool},
		{name: "unrelated source", sourceType: "acp.update", tool: tool},
		{name: "unrelated question", tool: tool, questionTool: "other-call"},
		{name: "cancelled question", tool: tool, questionState: "cancelled"},
		{name: "answered question", tool: tool, questionState: "answered"},
		{name: "title only", tool: strings.Replace(tool, `"name":"ExitPlanMode"`, `"title":"ExitPlanMode"`, 1)},
		{name: "unrelated kind", tool: strings.Replace(tool, "switch_mode", "other", 1)},
		{name: "invalid plan argument", tool: `{"toolCallId":"plan-call","name":"ExitPlanMode","kind":"switch_mode","rawInput":{"plan":["bad"]}}`, wantName: "ExitPlanMode"},
		{name: "oversized argument", tool: `{"toolCallId":"plan-call","name":"ExitPlanMode","kind":"switch_mode","rawInput":{"plan":"` + strings.Repeat("x", service.MaxToolDetailField) + `"}}`, wantName: "ExitPlanMode"},
		{name: "oversized encoded plan", tool: `{"toolCallId":"plan-call","name":"ExitPlanMode","kind":"switch_mode","rawInput":{"plan":"` + strings.Repeat("<", service.MaxToolDetailField/6+1) + `"}}`, wantName: "ExitPlanMode"},
		{name: "other native form keeps only name", tool: strings.Replace(tool, "ExitPlanMode", "AskUserQuestion", 1), wantName: "AskUserQuestion"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			session, kind := tc.session, tc.sourceType
			if session == "" {
				session = "bound-session"
			}
			if kind == "" {
				kind = acpPermissionSource
			}
			payload := `{"sessionId":"` + session + `","toolCall":` + tc.tool + `}`
			if tc.v2 {
				payload = `{"sessionId":"` + session + `","toolCall":{"toolCallId":"wrong"},"subject":{"type":"tool_call","toolCall":` + tc.tool + `}}`
			}
			offer := &model.InputRequest{RequestId: "portable-request", Choices: []*model.Choice{{Id: "once", Label: "Exact reply"}}}
			observation := &model.Observation{
				Session:      &model.SessionRef{SessionId: "bound-session"},
				Event:        &model.Observation_Input{Input: offer},
				SourceRecord: &model.Extension{Type: kind, MediaType: "application/json", Data: []byte(payload)},
			}
			q := service.Question{Status: tc.questionState, ProviderToolCallID: tc.questionTool}
			if q.Status == "" {
				q.Status = "pending"
			}
			if q.ProviderToolCallID == "" {
				q.ProviderToolCallID = "plan-call"
			}
			screen := &screen{}
			approvalTool := acpApprovalTool(observation, tc.v2)
			digest := acpApprovalPlanDigest(approvalTool)
			if tc.wantInput != "" {
				want := fmt.Sprintf("%x", sha256.Sum256([]byte("# Test the change\nRun the focused suite.")))
				if digest != want {
					t.Fatalf("plan digest = %q, want %q", digest, want)
				}
			} else if tc.wantName == "ExitPlanMode" && digest != "" {
				t.Fatalf("observation without plan evidence supplied a digest: %q", digest)
			}
			recordACPApprovalTool(screen, approvalTool, q, nil)
			if tc.wantName == "" {
				if len(screen.events) != 0 || len(screen.details) != 0 {
					t.Fatalf("unbound or unrecognized record supplied tool evidence: %+v %+v", screen.events, screen.details)
				}
			} else {
				if len(screen.events) != 1 || len(screen.details) != 1 {
					t.Fatalf("missing approval evidence: %+v %+v", screen.events, screen.details)
				}
				event, detail := screen.events[0], screen.details[0]
				wantToolID := tc.wantToolID
				if wantToolID == "" {
					wantToolID = "plan-call"
				}
				if got := acpPermissionToolCallID(observation, tc.v2); got != wantToolID {
					t.Fatalf("permission tool ID = %q, want %q", got, wantToolID)
				}
				if event.Kind != "tool_update" || event.ToolID != wantToolID || event.Name != tc.wantName ||
					event.Text != "" || event.CommanderInput != "" ||
					detail.Key != event.ToolID || detail.Name != tc.wantName || detail.Input != tc.wantInput {
					t.Fatalf("wrong approval evidence: %+v %+v", event, detail)
				}
			}
			wantChoices := []service.QuestionChoice{{ID: "once", Label: "Exact reply"}}
			if got := acpPermissionChoices(observation); !slices.Equal(got, wantChoices) {
				t.Fatalf("approval evidence changed the portable offer: %+v", got)
			}
		})
	}
}

func TestACPApprovalPlanDigestUsesTheUnchangedMarkdown(t *testing.T) {
	markdown := "  # Plan café\n\n"
	detail := &service.ToolDetail{Name: "ExitPlanMode", Input: `{"plan":"  # Plan café\n\n"}`}
	want := fmt.Sprintf("%x", sha256.Sum256([]byte(markdown)))
	if got := acpApprovalPlanDigest(detail); got != want {
		t.Fatalf("plan digest = %q, want %q", got, want)
	}
	detail.Input = ""
	if got := acpApprovalPlanDigest(detail); got != "" {
		t.Fatalf("permission without a plan supplied a digest: %q", got)
	}
}
