package device

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/actions"
)

func TestOwnerChatMailboxesReadMultipleProfilesWithoutBinding(t *testing.T) {
	const receivedPeer = "previous-peer"
	const sentPeer = "other-peer"
	first := newRequester(t, nil, false, nil)
	second := newRequester(t, nil, false, nil)
	first.creds.Session.User, second.creds.Session.User = "owner-first", "owner-second"
	first.handle, second.handle = "ryan", "ryan-other"
	prev := first.creds.Session
	resource := ownerChatResource(prev)
	first.policy.Resources = []actions.Resource{{ID: resource, Kind: "agent", Chat: true, Target: resource}}
	first.policy.Grants = []actions.Grant{{
		Peer: receivedPeer, Resource: resource, Action: actions.ChatAction, ExpiresAt: time.Now().Add(time.Hour), Approval: "auto",
	}}
	// Place a former peer in the archive beyond the recent live window.
	var originalID string
	for i := 0; i < 33; i++ {
		peer := receivedPeer
		if i > 0 {
			peer = "new-peer"
			first.policy.Grants[0].Peer = peer
		}
		id := newID()
		if i == 0 {
			originalID = id
		}
		payload, err := json.Marshal(actions.ChatPayload{MessageID: id, Text: "retained received note"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = actions.Execute(t.Context(), first.localConfig(prev), actions.Request{
			ID: id, Peer: peer, Resource: resource, Action: actions.ChatAction, Payload: payload, Deadline: time.Now().Add(time.Hour),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	_, peerKey := makeDevicePeer(t, sentPeer)
	second.policy.Pins[peerKey.Device] = peerKey
	out := chatSentContent{MessageID: key("sent-one"), Text: "sent in the other relay"}
	if err := second.storeChatSent(t.Context(), second.creds.Session, chatSentIntent{peer: sentPeer, content: out}); err != nil {
		t.Fatal(err)
	}
	manager := &Manager{
		servers: []Server{{ID: "first", Name: "One"}, {ID: "second", Name: "Two"}, {ID: "offline", Name: "Offline"}},
		agents:  map[string]*Agent{"first": first, "second": second},
	}
	handler := manager.Handler()
	request := func(verb string, input any, output any) bool {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", "/tray/"+verb, bytes.NewReader(raw)).WithContext(t.Context()))
		var reply struct {
			OK   bool
			Data json.RawMessage
		}
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		if reply.OK && output != nil {
			if err := json.Unmarshal(reply.Data, output); err != nil {
				t.Fatal(err)
			}
		}
		return reply.OK
	}
	type catalogueReply struct{ Profiles []chatMailboxProfile }
	var catalogue catalogueReply
	if !request("chat-mailboxes", struct{}{}, &catalogue) || len(catalogue.Profiles) != 3 {
		t.Fatalf("invalid mailbox catalogue: %+v", catalogue)
	}
	profiles := catalogue.Profiles
	if !profiles[0].Available || !profiles[1].Available || profiles[2].Available ||
		!slices.ContainsFunc(profiles[0].Peers, func(p chatMailboxPeer) bool { return p.ID == receivedPeer && p.HasInbox }) ||
		len(profiles[1].Peers) != 1 || profiles[1].Peers[0].ID != sentPeer || !profiles[1].Peers[0].HasSent {
		t.Fatalf("invalid account, archive, or unavailable state: %+v", catalogue)
	}

	var received actions.ChatHistoryResult
	in := chatMailboxQuery{ServerID: "first", AccountID: prev.User, PeerID: receivedPeer, Direction: "received"}
	if !request("chat-mailbox-page", in, &received) ||
		len(received.Messages) != 1 || received.Messages[0].MessageID != originalID {
		t.Fatalf("former peer history was not available: %+v", received)
	}
	var sent struct{ Messages []chatSentRecord }
	in = chatMailboxQuery{ServerID: "second", AccountID: second.creds.Session.User, PeerID: sentPeer, Direction: "sent"}
	if !request("chat-mailbox-page", in, &sent) || len(sent.Messages) != 1 || sent.Messages[0].Text != out.Text {
		t.Fatalf("outgoing body was not available: %+v", sent)
	}
	receivedStore := filepath.Join(first.localConfig(prev).StateDir, "chat", key(resource), "messages.json")
	if err := os.WriteFile(receivedStore, []byte("invalid mailbox"), 0600); err != nil {
		t.Fatal(err)
	}
	var afterCorruption catalogueReply
	if !request("chat-mailboxes", struct{}{}, &afterCorruption) || len(afterCorruption.Profiles) != 3 {
		t.Fatalf("invalid mailbox catalogue after a profile read failure: %+v", afterCorruption)
	}
	broken := afterCorruption.Profiles[0]
	if broken.Available || broken.Reason != "history-unavailable" || broken.AccountID != "" ||
		!afterCorruption.Profiles[1].Available {
		t.Fatalf("an unreadable profile hid another account or leaked its own scope: %+v", afterCorruption)
	}
	in.ServerID = "first"
	if request("chat-mailbox-page", in, nil) {
		t.Fatal("the second account was accepted on the first relay")
	}
	in.ServerID = "second"
	second.creds.Session.User = "replacement-account"
	if request("chat-mailbox-page", in, nil) {
		t.Fatal("a signed-out or replaced account remained readable")
	}
}
