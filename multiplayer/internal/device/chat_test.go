package device

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/testpilot"
)

func TestACChatAcrossRelayEdges(t *testing.T) {
	pilot := testpilot.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	ryan := startPeer(t, ctx, pilot, 0, "alice", nil)
	nick := startPeer(t, ctx, pilot, 1, "bob", nil)
	for _, who := range []*pilotPeer{ryan, nick} {
		who.must(t, ctx, "/tray/login", input{Handle: who.handle}, nil)
		who.waitOnline(t, ctx)
	}
	ryan.must(t, ctx, "/tray/request", input{Handle: nick.handle}, nil)
	nick.must(t, ctx, "/tray/accept", input{Handle: ryan.handle}, nil)

	call := func(who *pilotPeer, verb, token string, in chatInput, out any) string {
		t.Helper()
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/chat/"+verb, bytes.NewReader(raw)).WithContext(ctx)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		who.api.ServeHTTP(res, req)
		var envelope struct {
			Data  json.RawMessage
			Error string
		}
		if err := json.Unmarshal(res.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if envelope.Error == "" && out != nil {
			if err := json.Unmarshal(envelope.Data, out); err != nil {
				t.Fatal(err)
			}
		}
		return envelope.Error
	}
	must := func(who *pilotPeer, verb, token string, in chatInput, out any) {
		t.Helper()
		if err := call(who, verb, token, in, out); err != "" {
			t.Fatalf("%s %s: %s", who.handle, verb, err)
		}
	}
	var ryanBinding, nickBinding, replacement struct{ Token string }
	if err := call(ryan, "bind", "", chatInput{As: nick.handle, AllowFrom: ryan.handle}, nil); err == "" {
		t.Fatal("spoofed chat identity bound")
	}
	must(ryan, "bind", "", chatInput{As: ryan.handle, AllowFrom: nick.handle}, &ryanBinding)
	must(nick, "bind", "", chatInput{As: nick.handle, AllowFrom: ryan.handle}, &nickBinding)
	if err := call(nick, "wait", ryanBinding.Token, chatInput{}, nil); err == "" {
		t.Fatal("foreign binding read the inbox")
	}
	var sent, resend struct{ MessageID string }
	message := chatInput{To: nick.handle, Text: "ping", ID: "pilot-ping"}
	must(ryan, "send", ryanBinding.Token, message, &sent)
	must(ryan, "send", ryanBinding.Token, message, &resend)
	if sent.MessageID == "" || sent.MessageID != resend.MessageID {
		t.Fatal("send retry did not preserve correlation")
	}
	type inbox struct {
		Messages []struct{ ID, From, Text, MessageID, ReplyTo string }
	}
	var received inbox
	must(nick, "wait", nickBinding.Token, chatInput{WaitSeconds: 5}, &received)
	if len(received.Messages) != 1 || received.Messages[0].Text != "ping" ||
		received.Messages[0].From != ryan.handle || received.Messages[0].MessageID != sent.MessageID {
		t.Fatalf("unexpected delivery: %+v", received)
	}
	must(nick, "bind", "", chatInput{As: nick.handle, AllowFrom: ryan.handle}, &replacement)
	if err := call(nick, "wait", nickBinding.Token, chatInput{}, nil); err == "" {
		t.Fatal("old binding remained active after replacement")
	}
	reply := chatInput{Text: "pong", MessageID: received.Messages[0].ID}
	var firstReply, retryReply struct{ MessageID string }
	must(nick, "reply", replacement.Token, reply, &firstReply)
	must(nick, "bind", "", chatInput{As: nick.handle, AllowFrom: ryan.handle}, &replacement)
	must(nick, "reply", replacement.Token, reply, &retryReply)
	if firstReply.MessageID == "" || firstReply.MessageID != retryReply.MessageID {
		t.Fatal("reply retry changed identity after replacement")
	}
	var result inbox
	must(ryan, "wait", ryanBinding.Token, chatInput{WaitSeconds: 5, ReplyTo: sent.MessageID}, &result)
	if len(result.Messages) != 1 || result.Messages[0].Text != "pong" ||
		result.Messages[0].From != nick.handle || result.Messages[0].ReplyTo != sent.MessageID {
		t.Fatalf("unexpected reply: %+v", result)
	}
	// Enroll the owner-managed receiver, then use no Nick-side chat client.
	nick.managedChat.Store(true)
	var managed struct{ ReceiveMode string }
	must(nick, "bind-managed", "", chatInput{As: nick.handle, AllowFrom: ryan.handle, Anchor: nick.run}, &managed)
	if managed.ReceiveMode != "commander-managed" {
		t.Fatalf("managed mode not reported: %+v", managed)
	}
	if err := call(nick, "wait", replacement.Token, chatInput{}, nil); err == "" {
		t.Fatal("old Channels or tool-wait binding remained active in managed mode")
	}
	// A network helper restart leaves the owner opt-in armed. No chat process
	// reconnects or binds on the receiver's behalf.
	config := nick.agent.cfg
	nick.agent.Close()
	var err error
	nick.agent, err = New(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nick.agent.Close)
	nick.api = nick.agent.Handler()
	nick.waitOnline(t, ctx)
	var nonPing, managedPing struct{ MessageID string }
	must(ryan, "send", ryanBinding.Token, chatInput{To: nick.handle, Text: "not a ping", ID: "non-ping"}, &nonPing)
	must(ryan, "send", ryanBinding.Token, chatInput{To: nick.handle, Text: "ping", ID: "managed-ping"}, &managedPing)
	var managedResult inbox
	must(ryan, "wait", ryanBinding.Token, chatInput{WaitSeconds: 10, ReplyTo: managedPing.MessageID}, &managedResult)
	if len(managedResult.Messages) != 1 || managedResult.Messages[0].Text != "pong" ||
		managedResult.Messages[0].ReplyTo != managedPing.MessageID || nick.workspaceStarts.Load() != 1 {
		t.Fatalf("managed reply or sole turn missing: %+v, starts=%d", managedResult, nick.workspaceStarts.Load())
	}
	var messageMode struct{ AnswerMessages bool }
	must(nick, "bind-managed", "", chatInput{As: nick.handle, AllowFrom: ryan.handle, Anchor: nick.run, AnswerMessages: true}, &messageMode)
	if !messageMode.AnswerMessages {
		t.Fatal("message opt-in was not reported")
	}
	var question struct{ MessageID string }
	must(ryan, "send", ryanBinding.Token, chatInput{To: nick.handle, Text: "What is six times seven?", ID: "managed-question"}, &question)
	var answer inbox
	must(ryan, "wait", ryanBinding.Token, chatInput{WaitSeconds: 10, ReplyTo: question.MessageID}, &answer)
	if len(answer.Messages) != 1 || answer.Messages[0].Text != "42" || answer.Messages[0].From != nick.handle ||
		answer.Messages[0].ReplyTo != question.MessageID || nick.workspaceStarts.Load() != 2 {
		t.Fatalf("missing correlated real reply or unexpected worker start: %+v, starts=%d", answer, nick.workspaceStarts.Load())
	}
	var managedInbox inbox
	must(nick, "inbox-managed", "", chatInput{As: nick.handle}, &managedInbox)
	if len(managedInbox.Messages) == 0 || managedInbox.Messages[len(managedInbox.Messages)-1].Text != "What is six times seven?" {
		t.Fatalf("owner could not read the managed inbox: %+v", managedInbox)
	}
	must(nick, "unbind-managed", "", chatInput{As: nick.handle}, nil)
}
