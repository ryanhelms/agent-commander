package device

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"slices"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/identity"
)

// The relay checks friendship afresh at submission and claim. This date is
// only a local representation for code shared with expiring explicit bindings.
var friendChatStanding = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

func (a *Agent) setAutomaticFriendChat(client string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.chatMu.Lock()
	defer a.chatMu.Unlock()
	if a.automaticFriendChatClient != client {
		a.automaticFriendChatClient = client
		a.friendChatAppliedFor = ""
		a.friendChatSyncAt = time.Time{}
		clear(a.friendChatBindings)
	}
}

func (a *Agent) chatFriends(ctx context.Context, s identity.Session) ([]Friend, error) {
	var result struct{ Friends []Friend }
	if err := a.remote(ctx, s, "GET", "/v1/friends", nil, &result); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(result.Friends, func(f Friend) bool { return f.Status != "accepted" }), nil
}

func (a *Agent) isAutomaticFriendChatPeer(ctx context.Context, handle, peer string) bool {
	s, err := a.getSession(ctx)
	if err != nil {
		return false
	}
	_, err = a.automaticFriend(ctx, s, handle, peer)
	return err == nil
}

func (a *Agent) automaticFriend(ctx context.Context, s identity.Session, handle, peer string) (Friend, error) {
	a.mu.Lock()
	enabled := a.automaticFriendChatClient != "" && a.friendChatAppliedFor == s.User
	a.mu.Unlock()
	if !enabled {
		return Friend{}, errors.New("automatic friend chat is not active on this relay")
	}
	var profile control.User
	if err := a.remote(ctx, s, "GET", "/v1/profile", nil, &profile); err != nil {
		return Friend{}, err
	}
	if profile.Handle != handle || profile.User != s.User {
		return Friend{}, errors.New("chat handle must match the signed-in relay identity")
	}
	friends, err := a.chatFriends(ctx, s)
	if err != nil {
		return Friend{}, err
	}
	i := slices.IndexFunc(friends, func(f Friend) bool { return f.Handle == peer })
	if i == -1 {
		return Friend{}, errors.New("that handle is not an accepted friend on this relay")
	}
	return friends[i], nil
}

func (a *Agent) connectAutomaticFriendChat(ctx context.Context, s identity.Session, handle, peer string) (any, error) {
	if !idPattern.MatchString(handle) || !idPattern.MatchString(peer) || handle == peer {
		return nil, errors.New("provide your signed-in handle and a friend handle")
	}
	friend, err := a.automaticFriend(ctx, s, handle, peer)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.chatMu.Lock()
	defer a.chatMu.Unlock()
	if a.automaticFriendChatClient == "" || a.friendChatAppliedFor != s.User ||
		a.creds.Session.User != s.User || a.creds.Session.Device != s.Device {
		return nil, errors.New("automatic friend chat is not active on this relay")
	}
	receiver := a.friendChatReceiver(s, friend)
	if prior, ok := a.policy.FriendChatPeers[friend.User]; !ok || !prior.StartsAt.Equal(receiver.StartsAt) || prior.PeerHandle != peer {
		next := a.policy
		next.FriendChatPeers = maps.Clone(next.FriendChatPeers)
		if next.FriendChatPeers == nil {
			next.FriendChatPeers = make(map[string]managedChat)
		}
		next.FriendChatPeers[friend.User] = receiver
		if err := a.saveManagedChatPolicy(s, next); err != nil {
			return nil, err
		}
		a.policy = next
		for token, binding := range a.friendChatBindings {
			if binding.peer == friend.User {
				delete(a.friendChatBindings, token)
			}
		}
	}
	if a.friendChatBindings == nil {
		a.friendChatBindings = make(map[string]chatBinding)
	}
	binding := chatBinding{user: s.User, device: s.Device, resource: ownerChatResource(s), handle: handle,
		peer: friend.User, peerHandle: peer, expires: friendChatStanding, friendMode: true}
	for token, prior := range a.friendChatBindings {
		if prior.peer == binding.peer {
			binding.token = token
			break
		}
	}
	if binding.token == "" {
		binding.token = newID()
	}
	a.friendChatBindings[binding.token] = binding
	return map[string]any{"token": binding.token, "handle": handle, "peer": peer, "receiveMode": "commander-managed",
		"friendMode": true, "server": a.cfg.ServerID, "keepPaired": true, "fileExport": true, "fileQuestions": true, "threadedQuestions": true,
		"distinctReplies": true, "namedTopics": true, "questionFileFallback": true, "filePartBatches": true, "backgroundUploads": true}, nil
}

// The caller holds edit while publishing the device's opt-in and its local
// resource. Record intent first so a restart can still revoke a lost PUT reply.
func (a *Agent) applyFriendChat(ctx context.Context, s identity.Session, client string) error {
	resource := ownerChatResource(s)
	path := "/v1/chat-friends/" + url.PathEscape(resource)
	a.mu.Lock()
	registered := !a.policy.FriendChatStartedAt.IsZero()
	found := slices.ContainsFunc(a.policy.Resources, func(r actions.Resource) bool { return r.ID == resource && r.Chat })
	a.mu.Unlock()
	if client == "" {
		if !registered {
			return nil
		}
		if err := a.remote(ctx, s, "DELETE", path, nil, nil); err != nil {
			return err
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		next := a.policy
		next.FriendChatStartedAt = time.Time{}
		next.FriendChatPeers = nil
		if err := a.saveManagedChatPolicy(s, next); err != nil {
			return err
		}
		a.policy = next
		a.friendChatAppliedFor = ""
		return nil
	}
	if !found {
		var profile control.User
		if err := a.remote(ctx, s, "GET", "/v1/profile", nil, &profile); err != nil {
			return err
		}
		if _, err := a.publishResourceWithChat(ctx, s, input{
			ID: resource, Name: profile.Handle + " AC Chat", Kind: "agent", Target: resource,
		}, false, true); err != nil {
			return err
		}
	}
	if !registered {
		a.mu.Lock()
		next := a.policy
		next.FriendChatStartedAt = time.Now().UTC()
		err := a.saveManagedChatPolicy(s, next)
		if err == nil {
			a.policy = next
		}
		a.mu.Unlock()
		if err != nil {
			return err
		}
	}
	if err := a.remote(ctx, s, "PUT", path, map[string]any{}, nil); err != nil {
		return err
	}
	a.mu.Lock()
	if a.automaticFriendChatClient == client && a.creds.Session.User == s.User && a.creds.Session.Device == s.Device {
		a.friendChatAppliedFor = s.User
	}
	a.mu.Unlock()
	return nil
}

func (a *Agent) syncAutomaticFriendChat(ctx context.Context, s identity.Session, lease control.Lease) {
	a.mu.Lock()
	client, applied := a.automaticFriendChatClient, a.friendChatAppliedFor == s.User
	registered := !a.policy.FriendChatStartedAt.IsZero()
	now := time.Now()
	if (client == "" && !registered) || now.Before(a.friendChatSyncAt) {
		a.mu.Unlock()
		return
	}
	a.friendChatSyncAt = now.Add(2 * time.Second)
	a.mu.Unlock()
	if !applied || client == "" {
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		a.edit.Lock()
		a.mu.Lock()
		same := a.automaticFriendChatClient == client && a.creds.Session.User == s.User &&
			a.creds.Session.Device == s.Device
		a.mu.Unlock()
		if same {
			_ = a.applyFriendChat(probe, s, client)
		}
		a.edit.Unlock()
		cancel()
	}
	a.mu.Lock()
	active := client != "" && a.friendChatAppliedFor == s.User && a.automaticFriendChatClient == client
	a.mu.Unlock()
	if !active {
		return
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	friends, err := a.chatFriends(probe, s)
	cancel()
	if err != nil {
		return
	}
	a.managedChatMu.Lock()
	defer a.managedChatMu.Unlock()
	if !a.refreshFriendChatPeers(s, client, friends) {
		return
	}
	for _, friend := range friends {
		a.mu.Lock()
		receiver := a.policy.FriendChatPeers[friend.User]
		leaseCurrent := a.lease.Generation == lease.Generation && a.lease.Session == lease.Session &&
			a.lease.ExpiresAt.After(time.Now()) && a.automaticFriendChatClient == client
		a.mu.Unlock()
		if !leaseCurrent {
			return
		}
		receiver.FriendClient = client
		receiver.PeerHandle = friend.Handle
		a.scanManagedChat(ctx, s, receiver)
	}
}

func (a *Agent) refreshFriendChatPeers(s identity.Session, client string, friends []Friend) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.chatMu.Lock()
	defer a.chatMu.Unlock()
	if a.automaticFriendChatClient != client || a.creds.Session.User != s.User || a.creds.Session.Device != s.Device {
		return false
	}
	next := a.policy
	peers := make(map[string]managedChat, len(friends))
	changed := len(friends) != len(next.FriendChatPeers)
	for _, friend := range friends {
		receiver := a.friendChatReceiver(s, friend)
		prior, found := next.FriendChatPeers[friend.User]
		if found && prior.StartsAt.Equal(receiver.StartsAt) && prior.PeerHandle == friend.Handle {
			peers[friend.User] = prior
			continue
		}
		changed = true
		peers[friend.User] = receiver
	}
	for token, binding := range a.friendChatBindings {
		peer, found := peers[binding.peer]
		prior := next.FriendChatPeers[binding.peer]
		if !found || peer.PeerHandle != binding.peerHandle || !peer.StartsAt.Equal(prior.StartsAt) {
			delete(a.friendChatBindings, token)
		}
	}
	if !changed {
		return true
	}
	next.FriendChatPeers = peers
	if a.saveManagedChatPolicy(s, next) != nil {
		return false
	}
	a.policy = next
	return true
}

// The caller holds mu. A new friendship gets a new inbox cursor and upload
// scope, even if the same account is accepted again before the next poll.
func (a *Agent) friendChatReceiver(s identity.Session, friend Friend) managedChat {
	requested, _ := time.Parse(time.RFC3339Nano, friend.RequestedAt)
	start := a.policy.FriendChatStartedAt
	if requested.After(start) {
		start = requested
	}
	r := managedChat{Peer: friend.User, PeerHandle: friend.Handle, Device: s.Device, Resource: ownerChatResource(s),
		AnswerMessages: true, AnswerTextAttachments: true, StartsAt: start, ExpiresAt: friendChatStanding}
	if explicit := a.policy.ManagedChat; explicit != nil && explicit.Peer == friend.User && !requested.After(explicit.StartsAt) {
		r.After = explicit.After
	}
	return r
}

func (a *Agent) persistManagedReceiver(s identity.Session, receiver *managedChat) error {
	if receiver.FriendClient == "" {
		return a.setManagedChat(s, receiver)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.automaticFriendChatClient != receiver.FriendClient || a.creds.Session.User != s.User ||
		a.creds.Session.Device != s.Device || a.friendChatAppliedFor != s.User {
		return actions.ErrDenied
	}
	next := a.policy
	next.FriendChatPeers = maps.Clone(next.FriendChatPeers)
	next.FriendChatPeers[receiver.Peer] = *receiver
	if prior := next.ManagedChat; prior != nil && prior.Peer == receiver.Peer && prior.After != receiver.After {
		// Keep the explicit receiver caught up if the owner later turns off friend chat.
		copy := prior.clone()
		copy.After = receiver.After
		next.ManagedChat = &copy
	}
	if err := a.saveManagedChatPolicy(s, next); err != nil {
		return err
	}
	a.policy = next
	return nil
}

func (a *Agent) friendChatGrant(s identity.Session, child control.Child) (actions.Grant, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if child.GrantGroup != control.FriendChatSource || a.automaticFriendChatClient == "" ||
		a.friendChatAppliedFor != s.User || a.creds.Session.User != s.User || a.creds.Session.Device != s.Device ||
		child.Resource != ownerChatResource(s) || child.Owner != s.User || child.Device != s.Device ||
		(child.Action != actions.ChatAction && child.Action != actions.ChatFileAction) {
		return actions.Grant{}, false
	}
	return actions.Grant{Peer: child.Sender, Group: child.GrantGroup, Resource: child.Resource,
		Action: child.Action, ExpiresAt: child.ExpiresAt, Approval: "auto"}, true
}
