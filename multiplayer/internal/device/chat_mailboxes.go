package device

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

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

type chatMailboxCatalogueQuery struct {
	IfRevision string `json:"ifRevision,omitempty"`
}

type chatMailboxCatalogue struct {
	Profiles  []chatMailboxProfile `json:"profiles"`
	Revision  string               `json:"revision"`
	Unchanged bool                 `json:"unchanged,omitempty"`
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

func (a *Agent) knownChatMailboxPeers(s identity.Session) map[string]chatMailboxPeer {
	peers := make(map[string]chatMailboxPeer)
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
	for _, receiver := range a.policy.FriendChatPeers {
		if receiver.Device == s.Device {
			peers[receiver.Peer] = chatMailboxPeer{ID: receiver.Peer, Handle: receiver.PeerHandle}
		}
	}
	a.mu.Unlock()
	a.chatMu.Lock()
	if binding := a.chat; binding.user == s.User && binding.device == s.Device && binding.peer != "" {
		peer := peers[binding.peer]
		peer.ID, peer.Handle = binding.peer, binding.peerHandle
		peers[peer.ID] = peer
	}
	a.chatMu.Unlock()

	return peers
}

func (a *Agent) chatMailboxPeers(ctx context.Context, s identity.Session, peers map[string]chatMailboxPeer) ([]chatMailboxPeer, error) {
	received, err := actions.ChatHistoryPeers(ctx, a.localConfig(s), ownerChatResource(s))
	if err != nil {
		return nil, err
	}
	for _, id := range received {
		peer := peers[id]
		peer.ID, peer.HasInbox = id, true
		peers[id] = peer
	}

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

// A version depends on file metadata, without opening a body or scanning its
// archive and sent index. Atomic mailbox replacement also changes the inode.
type chatMailboxFileVersion struct {
	State    string
	Modified int64
	Size     int64
	Inode    uint64
	Mode     os.FileMode
}

func mailboxFileVersion(path string) chatMailboxFileVersion {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return chatMailboxFileVersion{State: "absent"}
	case err != nil:
		return chatMailboxFileVersion{State: "unavailable"}
	default:
		w := chatMailboxFileVersion{State: "present", Modified: info.ModTime().UnixNano(), Size: info.Size(), Mode: info.Mode()}
		if system, ok := info.Sys().(*syscall.Stat_t); ok {
			w.Inode = uint64(system.Ino)
		}
		return w
	}
}

type chatMailboxScope struct {
	profile chatMailboxProfile
	agent   *Agent
	session identity.Session
	peers   map[string]chatMailboxPeer
}

type chatMailboxScopeVersion struct {
	ServerID, RelayName, AccountID, Device, Handle string
	History                                        [2]chatMailboxFileVersion
	Outbox                                         []chatMailboxPeerVersion
}

type chatMailboxPeerVersion struct {
	ID, Handle string
	Index      chatMailboxFileVersion
}

// Enumerate local owner scopes without connecting to a relay. A conditional
// read stats only the live mailbox and sent index directories for its profiles.
func (m *Manager) chatMailboxes(ctx context.Context, in chatMailboxCatalogueQuery) (any, error) {
	if in.IfRevision != "" && !chatMessageID(in.IfRevision) {
		return nil, actions.ErrInvalid
	}
	m.mu.Lock()
	servers := m.orderedServersLocked()
	scopes := make([]chatMailboxScope, 0, len(servers))
	for _, server := range servers {
		scope := chatMailboxScope{profile: chatMailboxProfile{
			ServerID: server.ID, RelayName: server.Name, Reason: "profile-unavailable", Peers: []chatMailboxPeer{},
		}}
		if a := m.agents[server.ID]; a != nil && !m.certChanged[server.ID] {
			session, handle := a.chatOwner()
			if session.User != "" && session.Device != "" {
				scope.agent, scope.session = a, session
				scope.profile.AccountID, scope.profile.Handle = session.User, handle
			}
		}
		scopes = append(scopes, scope)
	}
	m.mu.Unlock()

	versions := make([]chatMailboxScopeVersion, 0, len(scopes))
	for i := range scopes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		scope := &scopes[i]
		p, a, s := scope.profile, scope.agent, scope.session
		v := chatMailboxScopeVersion{ServerID: p.ServerID, RelayName: p.RelayName}
		if a != nil {
			v.AccountID, v.Device, v.Handle = s.User, s.Device, p.Handle
			for n, path := range actions.ChatHistoryVersionFiles(a.localConfig(s), ownerChatResource(s)) {
				v.History[n] = mailboxFileVersion(path)
			}
			scope.peers = a.knownChatMailboxPeers(s)
			for _, peer := range scope.peers {
				v.Outbox = append(v.Outbox, chatMailboxPeerVersion{
					ID: peer.ID, Handle: peer.Handle, Index: mailboxFileVersion(filepath.Join(a.chatSentDir(s, peer.ID), "index")),
				})
			}
			slices.SortFunc(v.Outbox, func(a, b chatMailboxPeerVersion) int { return strings.Compare(a.ID, b.ID) })
		}
		versions = append(versions, v)
	}
	result := chatMailboxCatalogue{Profiles: []chatMailboxProfile{}}
	encoded, err := json.Marshal(versions)
	if err != nil {
		return nil, err
	}
	result.Revision = key(string(encoded))
	if in.IfRevision == result.Revision {
		for _, scope := range scopes {
			if scope.agent != nil && !m.stillOwnsChat(scope.profile.ServerID, scope.agent, scope.session) {
				return nil, actions.ErrUnavailable
			}
		}
		result.Unchanged = true
		return result, nil
	}
	for _, scope := range scopes {
		profile := scope.profile
		if a := scope.agent; a != nil {
			peers, err := a.chatMailboxPeers(ctx, scope.session, scope.peers)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !m.stillOwnsChat(profile.ServerID, a, scope.session) {
				profile.AccountID, profile.Handle = "", ""
			} else if err != nil {
				profile.AccountID, profile.Handle, profile.Reason = "", "", "history-unavailable"
				// A read error can clear without changing file timestamps. Never
				// let its result become a reusable unchanged answer.
				result.Revision = ""
			} else {
				profile.Peers, profile.Available, profile.Reason = peers, true, ""
			}
		}
		result.Profiles = append(result.Profiles, profile)
	}
	return result, nil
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
