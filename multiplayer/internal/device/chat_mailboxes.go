package device

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/identity"
)

type chatMailboxPeer struct {
	ID       string `json:"peerId"`
	Handle   string `json:"handle,omitempty"`
	HasInbox bool   `json:"hasInbox"`
	HasSent  bool   `json:"hasSent"`
}

type chatMailboxProfile struct {
	ServerID  string            `json:"serverId"`
	RelayName string            `json:"relayName"`
	AccountID string            `json:"accountId,omitempty"`
	Handle    string            `json:"handle,omitempty"`
	Available bool              `json:"available"`
	Reason    string            `json:"reason,omitempty"`
	Peers     []chatMailboxPeer `json:"peers"`
}

type chatMailboxQuery struct {
	ServerID  string `json:"serverId"`
	AccountID string `json:"accountId"`
	PeerID    string `json:"peerId"`
	Direction string `json:"direction"`
	Before    string `json:"before,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

func ownerChatResource(s identity.Session) string {
	return "chat-" + key(s.User+"\x00"+s.Device)
}

func (a *Agent) chatOwner() (identity.Session, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.creds.Session, a.handle
}

func (m *Manager) stillOwnsChat(serverID string, a *Agent, s identity.Session) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.agents[serverID] != a || m.certChanged[serverID] {
		return false
	}
	current, _ := a.chatOwner()
	return current.User == s.User && current.Device == s.Device
}

func (a *Agent) chatMailboxPeers(ctx context.Context, s identity.Session) ([]chatMailboxPeer, error) {
	received, err := actions.ChatHistoryPeers(ctx, a.localConfig(s), ownerChatResource(s))
	if err != nil {
		return nil, err
	}
	peers := make(map[string]chatMailboxPeer)
	for _, id := range received {
		peers[id] = chatMailboxPeer{ID: id, HasInbox: true}
	}
	// The peer key is pinned before an outbound journal is admitted, so the
	// pins also enumerate sent-only peers. Never read other account folders.
	a.mu.Lock()
	for _, pin := range a.policy.Pins {
		if pin.User != "" && pin.User != s.User {
			peer := peers[pin.User]
			peer.ID = pin.User
			peers[pin.User] = peer
		}
	}
	if receiver := a.policy.ManagedChat; receiver != nil && receiver.Device == s.Device {
		peer := peers[receiver.Peer]
		peer.ID, peer.Handle = receiver.Peer, receiver.PeerHandle
		peers[peer.ID] = peer
	}
	a.mu.Unlock()
	a.chatMu.Lock()
	if binding := a.chat; binding.user == s.User && binding.device == s.Device && binding.peer != "" {
		peer := peers[binding.peer]
		peer.ID, peer.Handle = binding.peer, binding.peerHandle
		peers[peer.ID] = peer
	}
	a.chatMu.Unlock()

	out := make([]chatMailboxPeer, 0, len(peers))
	for _, peer := range peers {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// An index marker is required before an attempted send is readable.
		dir, err := os.Open(filepath.Join(a.chatSentDir(s, peer.ID), "index"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if dir != nil {
			names, err := dir.Readdirnames(1)
			dir.Close()
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			peer.HasSent = len(names) != 0
		}
		if peer.HasInbox || peer.HasSent {
			out = append(out, peer)
		}
	}
	slices.SortFunc(out, func(a, b chatMailboxPeer) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// Enumerate local owner scopes without starting relay connections or refreshing
// credentials. Signed-out, inactive and pin-mismatched profiles have no pages.
func (m *Manager) chatMailboxes(ctx context.Context) (any, error) {
	m.mu.Lock()
	servers := m.orderedServersLocked()
	agents := make(map[string]*Agent, len(servers))
	for _, server := range servers {
		if !m.certChanged[server.ID] {
			agents[server.ID] = m.agents[server.ID]
		}
	}
	m.mu.Unlock()

	profiles := make([]chatMailboxProfile, 0, len(servers))
	for _, server := range servers {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		profile := chatMailboxProfile{
			ServerID: server.ID, RelayName: server.Name, Reason: "profile-unavailable", Peers: []chatMailboxPeer{},
		}
		if a := agents[server.ID]; a != nil {
			session, handle := a.chatOwner()
			if session.User != "" && session.Device != "" {
				peers, err := a.chatMailboxPeers(ctx, session)
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if m.stillOwnsChat(server.ID, a, session) {
					if err == nil {
						profile.AccountID, profile.Handle, profile.Peers = session.User, handle, peers
						profile.Available, profile.Reason = true, ""
					} else {
						profile.Reason = "history-unavailable"
					}
				}
			}
		}
		profiles = append(profiles, profile)
	}
	return map[string]any{"profiles": profiles}, nil
}

func (m *Manager) chatMailboxPage(ctx context.Context, in chatMailboxQuery) (any, error) {
	if in.ServerID == "" || in.AccountID == "" || in.PeerID == "" || len(in.PeerID) > 512 {
		return nil, actions.ErrInvalid
	}
	if in.Limit == 0 {
		in.Limit = 20
	}
	a, err := m.agentUse(in.ServerID, false)
	if err != nil {
		return nil, err
	}
	session, _ := a.chatOwner()
	if session.User != in.AccountID || session.Device == "" {
		return nil, actions.ErrDenied
	}
	var result any
	switch in.Direction {
	case "received":
		result, err = actions.ChatHistory(ctx, a.localConfig(session), ownerChatResource(session), in.PeerID, in.Before, in.Limit)
	case "sent":
		result, err = a.readChatSentHistory(ctx, session, in.PeerID, "", in.Before, in.Limit)
	default:
		return nil, actions.ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	if !m.stillOwnsChat(in.ServerID, a, session) {
		return nil, actions.ErrDenied
	}
	return result, nil
}
