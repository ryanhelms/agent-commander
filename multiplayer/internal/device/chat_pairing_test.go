package device

import (
	"testing"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/control"
)

func TestChatFileDebitRequiresMatchingOwnerGrant(t *testing.T) {
	start := time.Now().UTC().Truncate(time.Microsecond)
	end := start.Add(24 * time.Hour)
	paired := managedChat{PairingID: "pilot-pairing", WindowStartsAt: start}
	child := control.Child{Addressed: control.Addressed{Resource: "chat-pilot", Action: actions.ChatFileAction}, Sender: "peer"}
	local := actions.Grant{
		Resource: child.Resource, Action: child.Action, Peer: child.Sender,
		UsageID: chatPairingUsageID(paired, child.Action), Approval: "auto", ExpiresAt: end, MaxUses: 10,
	}
	debit := control.ChatFileDebit{PairingID: paired.PairingID, StartsAt: start, ExpiresAt: end, Used: 10, MaxUses: 10}

	t.Run("exact allowance including its final permitted use", func(t *testing.T) {
		grants := []actions.Grant{local}
		useChatFileDebit(grants, child, &debit)
		want := local
		want.MaxUses = 0
		if grants[0] != want {
			t.Fatalf("verified claim must satisfy only the count check: %+v", grants[0])
		}
	})
	t.Run("legacy claim", func(t *testing.T) {
		grants := []actions.Grant{local}
		useChatFileDebit(grants, child, nil)
		if grants[0] != local {
			t.Fatal("a claim without a debit changed the owner grant")
		}
	})
	for _, tc := range []struct {
		name   string
		change func(*actions.Grant, *control.Child, *control.ChatFileDebit)
	}{
		{"another window", func(_ *actions.Grant, _ *control.Child, proof *control.ChatFileDebit) {
			proof.StartsAt = start.Add(time.Hour)
		}},
		{"another pairing", func(_ *actions.Grant, _ *control.Child, proof *control.ChatFileDebit) { proof.PairingID = "different" }},
		{"another recipient resource", func(_ *actions.Grant, request *control.Child, _ *control.ChatFileDebit) {
			request.Resource = "different"
		}},
		{"another peer", func(_ *actions.Grant, request *control.Child, _ *control.ChatFileDebit) { request.Sender = "different" }},
		{"another action", func(_ *actions.Grant, request *control.Child, _ *control.ChatFileDebit) {
			request.Action = actions.ChatAction
		}},
		{"group grant", func(_ *actions.Grant, request *control.Child, _ *control.ChatFileDebit) { request.GrantGroup = "group" }},
		{"local cap differs", func(grant *actions.Grant, _ *control.Child, _ *control.ChatFileDebit) { grant.MaxUses = 8 }},
		{"local expiry differs", func(grant *actions.Grant, _ *control.Child, _ *control.ChatFileDebit) {
			grant.ExpiresAt = end.Add(time.Hour)
		}},
		{"owner approval required", func(grant *actions.Grant, _ *control.Child, _ *control.ChatFileDebit) { grant.Approval = "ask" }},
		{"local token budget", func(grant *actions.Grant, _ *control.Child, _ *control.ChatFileDebit) { grant.BudgetTokens = 10 }},
		{"invalid debit", func(_ *actions.Grant, _ *control.Child, proof *control.ChatFileDebit) { proof.Used++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, grant, proof := child, local, debit
			tc.change(&grant, &request, &proof)
			grants := []actions.Grant{grant}
			useChatFileDebit(grants, request, &proof)
			if grants[0] != grant {
				t.Fatalf("mismatched claim changed the owner grant: %+v", grants[0])
			}
		})
	}
}
