package device

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"slices"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/identity"
)

func (a *Agent) changeChatPairing(ctx context.Context, s identity.Session, receiver managedChat, method string, out any) error {
	path := "/v1/chat-pairings/" + url.PathEscape(receiver.Resource) + "/" + url.PathEscape(receiver.PeerHandle)
	return a.remote(ctx, s, method, path, map[string]string{"pairingId": receiver.PairingID}, out)
}

func (a *Agent) enrollChatPairing(ctx context.Context, s identity.Session, receiver *managedChat) error {
	a.mu.Lock()
	prior := a.policy.ManagedChat
	a.mu.Unlock()
	receiver.PairingID = newID()
	if prior != nil && prior.Peer == receiver.Peer && prior.Device == receiver.Device && prior.PairingID != "" {
		receiver.PairingID = prior.PairingID
		receiver.WindowStartsAt = prior.WindowStartsAt
		receiver.TurnsSettled = prior.TurnsSettled
	}
	var window control.ChatPairingWindow
	if err := a.changeChatPairing(ctx, s, *receiver, http.MethodPut, &window); err != nil {
		var refusal statusError
		if errors.As(err, &refusal) && refusal.code == http.StatusNotFound {
			return errors.New("relay does not expose this AC Chat pairing. Verify the inbox still exists and the relay supports keepPaired")
		}
		return err
	}
	return a.saveChatPairing(s, receiver, window)
}

func chatPairingUsageID(receiver managedChat, action string) string {
	return key(receiver.PairingID + "|" + receiver.WindowStartsAt.UTC().Format(time.RFC3339Nano) + "|" + action)
}

// Save the window and the matching local usage ledgers atomically. A retry
// after a lost relay response gets the same window and hence the same ledgers.
func (a *Agent) saveChatPairing(s identity.Session, receiver *managedChat, window control.ChatPairingWindow) error {
	if window.StartsAt.IsZero() || !window.ExpiresAt.After(window.StartsAt) {
		return errors.New("relay returned an invalid AC Chat pairing window")
	}
	if !receiver.WindowStartsAt.Equal(window.StartsAt) {
		receiver.TurnsSettled = 0
	}
	receiver.WindowStartsAt, receiver.ExpiresAt = window.StartsAt, window.ExpiresAt
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.creds.Session.User != s.User || a.creds.Session.Device != s.Device {
		return errors.New("local identity changed")
	}
	next := a.policy
	resource := slices.IndexFunc(next.Resources, func(r actions.Resource) bool { return r.ID == receiver.Resource })
	if resource < 0 {
		next.Resources = append(slices.Clone(next.Resources), actions.Resource{
			ID: receiver.Resource, Target: receiver.Resource, Kind: "agent", Chat: true, Name: receiver.Handle + " AC Chat",
		})
	} else if r := next.Resources[resource]; !r.Chat || r.Kind != "agent" || r.Target != r.ID || r.Workspace != "" || r.Coordinator {
		return errors.New("the local AC Chat inbox maps to a different resource")
	}
	next.ManagedChat = receiver
	next.Grants = slices.DeleteFunc(slices.Clone(next.Grants), func(g actions.Grant) bool {
		return g.Resource == receiver.Resource && g.Peer == receiver.Peer && g.Group == "" &&
			(g.Action == actions.ChatAction || g.Action == actions.ChatFileAction)
	})
	for _, limit := range []struct {
		action string
		uses   int
	}{{actions.ChatAction, control.ChatMessageUses}, {actions.ChatFileAction, control.ChatFileUses}} {
		next.Grants = append(next.Grants, grantDefaults(actions.Grant{
			ID: grantID(receiver.Resource, receiver.Peer, limit.action), UsageID: chatPairingUsageID(*receiver, limit.action),
			Peer: receiver.Peer, Resource: receiver.Resource, Action: limit.action, Approval: "auto",
			ExpiresAt: window.ExpiresAt, MaxUses: limit.uses,
		}))
	}
	if err := a.saveManagedChatPolicy(s, next); err != nil {
		return err
	}
	a.policy = next
	a.chatMu.Lock()
	if a.chat.pairingID == receiver.PairingID {
		a.chat.expires = receiver.ExpiresAt
	}
	a.chatMu.Unlock()
	return nil
}

func (a *Agent) clearChatPairing(s identity.Session, receiver managedChat, revoked bool) error {
	cfg := a.localConfig(s)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.creds.Session.User != s.User || a.creds.Session.Device != s.Device {
		return errors.New("local identity changed")
	}
	next := a.policy
	next.ManagedChat = nil
	next.Grants = slices.DeleteFunc(slices.Clone(next.Grants), func(g actions.Grant) bool {
		return revoked && g.Resource == receiver.Resource && g.Peer == receiver.Peer && g.Group == "" &&
			g.UsageID == chatPairingUsageID(receiver, g.Action)
	})
	if err := a.saveManagedChatPolicy(s, next); err != nil {
		return err
	}
	a.policy = next
	_ = os.RemoveAll(managedPageScope(cfg.StateDir, receiver))
	a.chatMu.Lock()
	if a.chat.pairingID == receiver.PairingID {
		a.chat = chatBinding{}
	}
	a.chatMu.Unlock()
	return nil
}

func chatPairingUnavailable(err error) bool {
	var refusal statusError
	return errors.As(err, &refusal) && (refusal.code == http.StatusNotFound || refusal.code == http.StatusForbidden)
}

func (a *Agent) renewChatPairing(ctx context.Context, s identity.Session) {
	a.mu.Lock()
	registered := a.policy.ManagedChat
	a.mu.Unlock()
	now := time.Now()
	if registered == nil || registered.PairingID == "" || registered.Device != s.Device ||
		registered.ExpiresAt.After(now.Add(time.Hour)) {
		return
	}
	a.edit.Lock()
	defer a.edit.Unlock()
	a.managedChatMu.Lock()
	defer a.managedChatMu.Unlock()
	a.mu.Lock()
	current := a.policy.ManagedChat
	a.mu.Unlock()
	if current != registered || now.Before(a.chatRenewAt) {
		return
	}
	a.chatRenewAt = now.Add(15 * time.Second)
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var window control.ChatPairingWindow
	err := a.changeChatPairing(probe, s, *registered, http.MethodPost, &window)
	switch {
	case err == nil:
		receiver := *registered
		_ = a.saveChatPairing(s, &receiver, window)
	case chatPairingUnavailable(err):
		_ = a.clearChatPairing(s, *registered, false)
	}
}

// Only the authenticated claim of this part can satisfy its local count check.
// The direct owner grant, its expiry, and all action receipts remain in force.
// An older relay or a mismatch falls back to counting the local receipts.
func useChatFileDebit(grants []actions.Grant, child control.Child, debit *control.ChatFileDebit) {
	if debit == nil || child.Action != actions.ChatFileAction || child.GrantGroup != "" ||
		debit.PairingID == "" || debit.StartsAt.IsZero() || !debit.ExpiresAt.After(debit.StartsAt) ||
		debit.Used < 1 || debit.Used > debit.MaxUses {
		return
	}
	usageID := chatPairingUsageID(managedChat{PairingID: debit.PairingID, WindowStartsAt: debit.StartsAt}, child.Action)
	for i, grant := range grants {
		if grant.Resource == child.Resource && grant.Peer == child.Sender && grant.Group == "" && grant.Action == child.Action &&
			grant.Approval == "auto" && grant.BudgetTokens == 0 && grant.MaxUses > 0 &&
			int64(grant.MaxUses) == debit.MaxUses && grant.UsageID == usageID && grant.ExpiresAt.Equal(debit.ExpiresAt) {
			grants[i].MaxUses = 0 // This single action has already consumed one use of the same allowance.
			return
		}
	}
}
