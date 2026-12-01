package device

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/testpilot"
)

func TestFriendChatAutomaticAccessAndReplies(t *testing.T) {
	testFriendChatAutomaticAccessAndReplies(t, "")
}

func TestFriendChatLiveProviders(t *testing.T) {
	socket := os.Getenv("PILOT_TEST_FRIEND_CHAT_SOCKET")
	if socket == "" {
		t.Skip("set PILOT_TEST_FRIEND_CHAT_SOCKET to a disposable service with Claude and Codex credentials")
	}
	testFriendChatAutomaticAccessAndReplies(t, socket)
}

func testFriendChatAutomaticAccessAndReplies(t *testing.T, socket string) {
	p := testpilot.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	start := func(edge int, handle, provider string) *pilotPeer {
		who := startPeerWithConfig(t, ctx, p, edge, handle, func(cfg *Config) {
			if socket != "" {
				cfg.CommanderSocket = socket
			} else {
				cfg.managedPageFixtureBytes = 64
			}
		})
		who.agent.setAutomaticFriendChat(provider)
		return who
	}
	alice := start(0, "alice", "codex")
	bob := start(1, "bob", "claude")
	carol := start(1, "carol", "codex")
	for _, who := range []*pilotPeer{alice, bob, carol} {
		who.must(t, ctx, "/tray/login", input{Handle: who.handle}, nil)
		who.waitOnline(t, ctx)
	}
	friends := func(peer *pilotPeer) {
		alice.must(t, ctx, "/tray/request", input{Handle: peer.handle}, nil)
		peer.must(t, ctx, "/tray/accept", input{Handle: alice.handle}, nil)
	}
	friends(bob)
	call := func(who *pilotPeer, verb, token string, in chatInput, out any) string {
		t.Helper()
		data, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, "/chat/"+verb, bytes.NewReader(data)).WithContext(ctx)
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		who.api.ServeHTTP(response, request)
		var wire struct {
			OK    bool
			Data  json.RawMessage
			Error string
		}
		if err := json.Unmarshal(response.Body.Bytes(), &wire); err != nil {
			t.Fatal(err)
		}
		if !wire.OK {
			return wire.Error
		}
		if out != nil {
			if err := json.Unmarshal(wire.Data, out); err != nil {
				t.Fatal(err)
			}
		}
		return ""
	}
	type binding struct {
		Token, Peer string
		FriendMode  bool
	}
	connect := func(who, peer *pilotPeer) binding {
		t.Helper()
		var out binding
		for {
			if refusal := call(who, "connect-managed", "", chatInput{As: who.handle, Peer: peer.handle}, &out); refusal == "" {
				break
			}
			if !wait(ctx, 100*time.Millisecond) {
				t.Fatalf("%s could not connect to accepted friend %s", who.handle, peer.handle)
			}
		}
		if !out.FriendMode || out.Peer != peer.handle || out.Token == "" {
			t.Fatalf("wrong friend chat binding: %+v", out)
		}
		return out
	}
	left, right := connect(alice, bob), connect(bob, alice)
	if refusal := call(alice, "connect-managed", "", chatInput{As: alice.handle, Peer: carol.handle}, nil); refusal == "" {
		t.Fatal("an unaccepted peer obtained a binding")
	}
	friends(carol)
	second := connect(alice, carol)
	if left.Token == second.Token {
		t.Fatal("different friends share a local binding")
	}
	send := func(who *pilotPeer, binding binding, id string) {
		t.Helper()
		var sent struct{ MessageID string }
		question := "What is six times seven?"
		if socket != "" {
			question += " Reply with just the number."
		}
		if refusal := call(who, "send", binding.Token, chatInput{
			To: binding.Peer, ID: id, Text: question, ExpectReply: true,
		}, &sent); refusal != "" || sent.MessageID == "" {
			t.Fatalf("send to %s: %s", binding.Peer, refusal)
		}
		var reply struct{ Messages []actions.ChatNote }
		for {
			if refusal := call(who, "wait", binding.Token, chatInput{ReplyTo: sent.MessageID, WaitSeconds: 3}, &reply); refusal != "" {
				t.Fatal(refusal)
			}
			if len(reply.Messages) > 0 || ctx.Err() != nil {
				break
			}
		}
		if len(reply.Messages) != 1 || strings.TrimSpace(reply.Messages[0].Text) != "42" || reply.Messages[0].ReplyTo != sent.MessageID {
			t.Fatalf("missing a correlated management reply for %s: %+v", binding.Peer, reply)
		}
	}
	send(bob, right, "from-bob")
	if socket != "" {
		send(alice, left, "from-alice")
		t.Log("Both live providers replied without a receiving chat or coordinator anchor")
		return
	}
	// Submit more questions than the old pairing's ten automatic turns.
	for i := range managedChatTurnLimit + 1 {
		send(alice, left, fmt.Sprintf("question-%d", i))
	}
	send(alice, second, "second-friend")
	source := filepath.Join(t.TempDir(), "friend-question.txt")
	text := fmt.Sprintf("page=00%57s"+"page=01%57s", "", "")
	if err := os.WriteFile(source, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	const uploadID = "friend-background-upload"
	if refusal := call(alice, "queue-file", second.Token, chatInput{
		To: carol.handle, ID: uploadID, UploadPath: source, Question: "Many pages fixture", ExpectReply: true,
	}, nil); refusal != "" {
		t.Fatalf("queue a background upload to a friend: %s", refusal)
	}
	var messageID string
	for {
		var upload chatUploadProgress
		if refusal := call(alice, "upload-status", second.Token, chatInput{ID: uploadID}, &upload); refusal != "" {
			t.Fatal(refusal)
		}
		if upload.DeliveryVerified != nil && *upload.DeliveryVerified {
			messageID = upload.MessageID
			break
		}
		if !wait(ctx, 100*time.Millisecond) {
			t.Fatalf("background friend upload did not verify: %+v", upload)
		}
	}

	if messageID == "" {
		t.Fatal("verified friend upload did not return its message ID")
	}
	for {
		var reply struct{ Messages []actions.ChatNote }
		if refusal := call(alice, "wait", second.Token, chatInput{ReplyTo: messageID, WaitSeconds: 3}, &reply); refusal != "" {
			t.Fatal(refusal)
		}
		if len(reply.Messages) == 0 && ctx.Err() == nil {
			continue
		}
		if len(reply.Messages) != 1 || reply.Messages[0].ReplyTo != messageID || reply.Messages[0].Text != "2 pages verified" {
			t.Fatalf("friend provider did not return one correlated paged answer: %+v", reply)
		}
		break
	}

	alice.must(t, ctx, "/tray/unfriend", input{Handle: bob.handle}, nil)
	if refusal := call(alice, "send", left.Token, chatInput{To: bob.handle, ID: "removed", Text: "after unfriend"}, nil); refusal == "" {
		t.Fatal("removed friendship still admitted a chat")
	}
	send(alice, second, "other-friend-still-active")
	carol.agent.setAutomaticFriendChat("")
	for {
		s, err := alice.agent.getSession(ctx)
		if err != nil {
			t.Fatal(err)
		}
		resources, err := alice.agent.resources(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, r := range resources {
			if r.Handle == carol.handle && r.Kind == "agent" {
				found = true
			}
		}
		if !found {
			break
		}
		if !wait(ctx, 100*time.Millisecond) {
			t.Fatal("disabling friend chat left relay access active")
		}
	}
}
