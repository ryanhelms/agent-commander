package device

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"agentcommander.network/pilot/internal/control"
)

// The real device handler uses a fake local Commander proof and fake relay;
// no external account or network service is involved.
func TestNetworkSubmitExistingRoundedIntentConflictsAndReceiptRemains(t *testing.T) {
	var sends atomic.Int32
	payloads := make(chan string, 2)
	agent := newRequester(t, []control.Resource{{ID: "shared", Actions: []string{"agent.ask"}}}, false, func(_ control.Child, payload json.RawMessage) any {
		sends.Add(1)
		payloads <- string(payload)
		return map[string]string{"payload": string(payload)}
	})
	peer, socket := startPilotCommander(t, "precision")
	agent.cfg.CommanderSocket = socket
	peer.api = agent.Handler()
	makeSubmit := func(id, number string) Submit {
		return Submit{ID: id, Targets: []Target{{Resource: "shared", Action: "agent.ask", Payload: json.RawMessage(`{"n":` + number + `}`)}}}
	}
	// Seed exactly the intent the former MCP float64 decoding delivered.
	peer.must(t, t.Context(), "/coordinator/submit", makeSubmit("legacy", "9007199254740992"), nil)
	if _, why := peer.call(t, t.Context(), "/coordinator/submit", makeSubmit("legacy", "9007199254740993")); !strings.Contains(why, "different intent") {
		t.Fatalf("changed legacy intent was not refused: %q", why)
	}
	if sends.Load() != 1 {
		t.Fatalf("conflict sent %d operations", sends.Load())
	}
	var receipt struct {
		ID       string `json:"id"`
		Children []struct {
			ID string `json:"id"`
		} `json:"children"`
	}
	peer.must(t, t.Context(), "/coordinator/receipt", map[string]string{"id": "legacy"}, &receipt)
	if receipt.ID != "legacy" || len(receipt.Children) != 1 || receipt.Children[0].ID == "" {
		t.Fatalf("legacy receipt unavailable: %+v", receipt)
	}
	if sends.Load() != 1 {
		t.Fatalf("receipt repeated a submission: %d", sends.Load())
	}
	if got := <-payloads; got != `{"n":9007199254740992}` {
		t.Fatalf("old payload: %s", got)
	}
	peer.must(t, t.Context(), "/coordinator/submit", makeSubmit("fresh", "9007199254740993"), nil)
	if got := <-payloads; got != `{"n":9007199254740993}` {
		t.Fatalf("fresh payload lost precision: %s", got)
	}
	if sends.Load() != 2 {
		t.Fatalf("unexpected send count: %d", sends.Load())
	}
}
