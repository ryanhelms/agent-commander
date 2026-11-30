package device

import (
	"testing"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/identity"
)

// A press on a remote plugin page needs the owner's current Control
// hand-over, which itself rests on a Consult or Suggest grant: it ends when
// the hand-over runs out, is handed back, or the grant goes.
func TestPluginPagePressNeedsACurrentHandover(t *testing.T) {
	ask := actions.Grant{Peer: "peer-ines", Resource: "res-1", Action: "agent.ask", ExpiresAt: time.Now().Add(time.Hour)}
	a := &Agent{policy: localPolicy{Grants: []actions.Grant{ask}}}
	if a.controlled("peer-ines", "res-1") {
		t.Fatal("controlled without a hand-over")
	}
	a.handovers = map[string]time.Time{"peer-ines|res-1": time.Now().Add(time.Minute)}
	if !a.controlled("peer-ines", "res-1") || a.controlled("peer-cy", "res-1") || a.controlled("peer-ines", "res-2") {
		t.Fatal("the hand-over does not cover exactly its peer and resource")
	}
	a.policy.Grants = nil
	if a.controlled("peer-ines", "res-1") {
		t.Fatal("controlled after the Consult grant was revoked")
	}
	a.policy.Grants = []actions.Grant{ask}
	a.handovers["peer-ines|res-1"] = time.Now().Add(-time.Second)
	if a.controlled("peer-ines", "res-1") {
		t.Fatal("controlled after the hand-over ended")
	}
	if cfg := a.localConfig(identity.Session{User: "owner"}); cfg.Controlled == nil {
		t.Fatal("the action config carries no Control check")
	}
}
