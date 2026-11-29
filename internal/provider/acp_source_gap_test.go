package provider

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	model "agent-acp.local/sdks/go/model"
	"agentcommander/internal/service"
	"google.golang.org/protobuf/proto"
)

func TestLiveACPObservationGapReference(t *testing.T) {
	const boundary = "previous-observation-cursor"
	const turn = "current-turn"
	session := service.NativeSession{HarnessInstance: "fixture", SessionID: "current-session"}
	observation := &model.Observation{
		Session:      &model.SessionRef{HarnessInstance: session.HarnessInstance, SessionId: session.SessionID},
		Cursor:       boundary,
		TurnId:       turn,
		SourceCursor: proto.String("unrelated-provider-record"),
		Event:        &model.Observation_Gap{Gap: &model.HistoryGap{Reason: "expired output"}},
	}
	wantCursor := fmt.Sprintf("gap-%x", sha256.Sum256([]byte(boundary)))

	for _, tc := range []struct {
		name        string
		recoverable bool
		text        string
	}{
		{name: "recoverable", recoverable: true, text: "Pending requests and turn results were preserved"},
		{name: "stalled", text: "Turn delivery may be uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			publisher := newACPSourcePublisher()
			publisher.queue.bind(session)
			console := &screen{}
			publisher.showObservationGap(t.Context(), console, observation, tc.recoverable)
			publisher.queue.close()

			if len(console.events) != 1 || console.events[0].ACP == nil {
				t.Fatalf("expected one console event with a gap reference, got %+v", console.events)
			}
			event := console.events[0]
			if event.Kind != "output" || !strings.Contains(event.Text, tc.text) {
				t.Errorf("unexpected console gap event: %+v", event)
			}
			ref := event.ACP
			if ref.Source != "live" || ref.Cursor != wantCursor || ref.Kind != "agentacp.gap" || ref.TurnID != turn {
				t.Errorf("incorrect live gap reference: %+v", ref)
			}
			if event.ToolID != "" || ref.MessageID != "" || ref.PageCursor != "" || len(console.details) != 0 {
				t.Errorf("gap event links an unrelated tool or record: event=%+v ref=%+v", event, ref)
			}
			updates := publisher.queue.get(nil)
			if len(updates) != 1 || updates[0].Cursor != wantCursor || updates[0].Kind != service.LiveObservationKind ||
				updates[0].Session != session || updates[0].TurnID != turn {
				t.Errorf("console gap does not address the scoped source update: %+v", updates)
			}
		})
	}
}
