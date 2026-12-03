package device

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/testpilot"
	"github.com/jackc/pgx/v5/pgxpool"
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
		if out != nil {
			data := envelope.Data
			if envelope.Error != "" {
				data = res.Body.Bytes()
			}
			if err := json.Unmarshal(data, out); err != nil {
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
	type outbox struct {
		To, NextBefore string
		Messages       []chatSentRecord
	}
	var sentNotes outbox
	must(ryan, "sent", ryanBinding.Token, chatInput{Limit: 32}, &sentNotes)
	if sentNotes.To != nick.handle || len(sentNotes.Messages) != 1 || sentNotes.Messages[0].MessageID != sent.MessageID ||
		sentNotes.Messages[0].Text != "ping" || sentNotes.Messages[0].AttemptedAt.IsZero() {
		t.Fatalf("sender did not retain one inline copy across a retry: %+v", sentNotes)
	}
	var otherSentNotes outbox
	must(nick, "sent", nickBinding.Token, chatInput{Limit: 32}, &otherSentNotes)
	if len(otherSentNotes.Messages) != 0 {
		t.Fatalf("recipient read a sender's local record: %+v", otherSentNotes)
	}
	if err := call(nick, "sent", nickBinding.Token, chatInput{Limit: 32, Before: sent.MessageID}, nil); err == "" {
		t.Fatal("another account was allowed to page using the sender's cursor")
	}
	type inbox struct {
		Messages []struct {
			ID, From, Text, MessageID, ReplyTo string
			Attachment                         *actions.ChatAttachment
			Topic                              *actions.ChatTopic
			DeliveryOnly, ExpectReply          bool
		}
	}
	var received inbox
	must(nick, "wait", nickBinding.Token, chatInput{WaitSeconds: 5}, &received)
	if len(received.Messages) != 1 || received.Messages[0].Text != "ping" ||
		received.Messages[0].From != ryan.handle || received.Messages[0].MessageID != sent.MessageID {
		t.Fatalf("unexpected delivery: %+v", received)
	}
	type inboxReceipt struct {
		Status, InboxID, MessageID string
		Topic                      *actions.ChatTopic
		DeliveryVerified           bool
	}
	var proof inboxReceipt
	must(nick, "message-status", nickBinding.Token, chatInput{MessageID: sent.MessageID}, &proof)
	if proof.Status != "unsubmitted" || proof.DeliveryVerified {
		t.Fatalf("a recipient could read a receipt from the sender's journal: %+v", proof)
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		must(ryan, "message-status", ryanBinding.Token, chatInput{MessageID: sent.MessageID}, &proof)
		if proof.DeliveryVerified {
			if proof.Status != "completed" || proof.MessageID != sent.MessageID || proof.InboxID != received.Messages[0].ID {
				t.Fatalf("signed mailbox receipt does not match the note: %+v", proof)
			}
			break
		}
		if time.Now().After(deadline) || !wait(ctx, 100*time.Millisecond) {
			t.Fatalf("sender did not get a signed mailbox receipt: %+v", proof)
		}
	}
	if err := call(ryan, "message-status", nickBinding.Token, chatInput{MessageID: sent.MessageID}, nil); err == "" {
		t.Fatal("a foreign binding could read an outgoing receipt")
	}
	must(nick, "bind", "", chatInput{As: nick.handle, AllowFrom: ryan.handle}, &replacement)
	if err := call(nick, "wait", nickBinding.Token, chatInput{}, nil); err == "" {
		t.Fatal("old binding remained active after replacement")
	}
	// Reconnect the sender and replay the same inline intent. The caller's
	// operation ID is scoped to the mailbox and peer, not the binding token.
	oldSender := ryanBinding.Token
	must(ryan, "bind", "", chatInput{As: ryan.handle, AllowFrom: nick.handle}, &ryanBinding)
	if ryanBinding.Token == oldSender {
		t.Fatal("the sender fixture did not replace its binding")
	}
	must(ryan, "send", ryanBinding.Token, message, &resend)
	if resend.MessageID != sent.MessageID {
		t.Fatal("reconnecting changed the logical inline message ID")
	}
	must(ryan, "message-status", ryanBinding.Token, chatInput{MessageID: resend.MessageID}, &proof)
	if !proof.DeliveryVerified || proof.InboxID != received.Messages[0].ID {
		t.Fatalf("replay lost the original signed receipt: %+v", proof)
	}
	changed := message
	changed.Text = "different intent"
	if err := call(ryan, "send", ryanBinding.Token, changed, nil); err == "" {
		t.Fatal("a reconnect allowed the same operation ID to be reused for different text")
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
	// Previously delivered notes must not exhaust interactive messaging when
	// the owner enables the smaller, independent managed turn budget.
	for index := 0; index < managedChatTurnLimit; index++ {
		must(ryan, "send", ryanBinding.Token, chatInput{To: nick.handle, Text: "previous note",
			ID: fmt.Sprintf("previous-note-%d", index)}, nil)
	}
	var previous inbox
	must(nick, "wait", replacement.Token, chatInput{After: received.Messages[0].ID, WaitSeconds: 5}, &previous)
	for len(previous.Messages) < managedChatTurnLimit {
		if !wait(ctx, 100*time.Millisecond) {
			t.Fatal("previous messages were not delivered")
		}
		must(nick, "wait", replacement.Token, chatInput{After: received.Messages[0].ID}, &previous)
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
	// A second local client can use the same managed mailbox without
	// interrupting the first. The owner's stop applies to both sessions.
	var managedClients [2]struct{ Token string }
	for i := range managedClients {
		must(nick, "connect-managed", "", chatInput{As: nick.handle}, &managedClients[i])
	}
	for _, client := range managedClients {
		var notes inbox
		must(nick, "wait", client.Token, chatInput{}, &notes)
		found := false
		for _, note := range notes.Messages {
			found = found || note.MessageID == managedPing.MessageID
		}
		if !found {
			t.Fatal("a managed client could not read the shared inbox")
		}
	}
	must(nick, "unbind-managed", "", chatInput{As: nick.handle}, nil)
	for _, client := range managedClients {
		if err := call(nick, "wait", client.Token, chatInput{}, nil); err == "" {
			t.Fatal("a managed client retained its local binding after stop")
		}
	}
	var messageMode struct{ AnswerMessages bool }
	must(nick, "bind-managed", "", chatInput{As: nick.handle, AllowFrom: ryan.handle, Anchor: nick.run, AnswerMessages: true, KeepPaired: true}, &messageMode)
	if !messageMode.AnswerMessages {
		t.Fatal("message opt-in was not reported")
	}
	var status, question struct{ MessageID string }
	must(ryan, "send", ryanBinding.Token, chatInput{To: nick.handle, Text: "Pilot status update", ID: "managed-status",
		DeliveryOnly: true}, &status)
	var statusInbox inbox
	deadline := time.Now().Add(5 * time.Second)
	for {
		must(nick, "inbox-managed", "", chatInput{As: nick.handle}, &statusInbox)
		if notes := statusInbox.Messages; len(notes) > 0 && notes[len(notes)-1].MessageID == status.MessageID {
			if !notes[len(notes)-1].DeliveryOnly {
				t.Fatal("delivery-only intent was lost")
			}
			break
		}
		if time.Now().After(deadline) || !wait(ctx, 100*time.Millisecond) {
			t.Fatal("delivery-only status was not visible in the inbox")
		}
	}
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
	// Nick reconnects for outbound messages while his managed receiver stays
	// enabled. Ryan's own managed Codex receiver can answer with his chat closed.
	must(ryan, "bind-managed", "", chatInput{As: ryan.handle, AllowFrom: nick.handle, Anchor: ryan.run, AnswerMessages: true}, nil)
	var nickSender struct{ Token string }
	must(nick, "connect-managed", "", chatInput{As: nick.handle}, &nickSender)
	var reverseQuestion struct{ MessageID string }
	must(nick, "send", nickSender.Token, chatInput{To: ryan.handle, Text: "What is six times seven?", ID: "reverse-question"}, &reverseQuestion)
	var reverseAnswer inbox
	must(nick, "wait", nickSender.Token, chatInput{WaitSeconds: 10, ReplyTo: reverseQuestion.MessageID}, &reverseAnswer)
	if len(reverseAnswer.Messages) != 1 || reverseAnswer.Messages[0].Text != "42" || reverseAnswer.Messages[0].From != ryan.handle ||
		reverseAnswer.Messages[0].ReplyTo != reverseQuestion.MessageID || ryan.workspaceStarts.Load() != 1 {
		t.Fatalf("missing correlated reply from managed Codex: %+v", reverseAnswer)
	}
	// The logical message is larger than one relay envelope. Deliver the last
	// part before the others, then verify one intact inbox item and exact bytes.
	const partSize = 32 << 10
	contents := bytes.Repeat([]byte("A UTF-8 message with no 4 KiB limit: café\n"), 12000)
	digest := sha256.Sum256(contents)
	attachment := actions.ChatAttachment{Name: "long-note.txt", Size: int64(len(contents)), SHA256: hex.EncodeToString(digest[:])}
	managedSender := ryanBinding
	must(ryan, "connect-managed", "", chatInput{As: ryan.handle}, &managedSender)
	last := (len(contents) - 1) / partSize
	var transfer struct{ MessageID string }
	uploadID := "long-note"
	type transferStatus struct {
		Parts []struct {
			Index      int64
			Status     string
			Attachment *actions.ChatAttachment
		}
	}
	for progress := 0; progress <= last; progress++ {
		index := (progress + last) % (last + 1)
		part := &actions.ChatFilePart{ChatAttachment: attachment, Index: int64(index), Data: contents[index*partSize : min((index+1)*partSize, len(contents))]}
		if progress == 0 {
			// The next chat has no tool result from the initial submission.
			must(ryan, "file-part", managedSender.Token, chatInput{To: nick.handle, ID: uploadID, File: part}, nil)
			uploadID = ""
			must(ryan, "connect-managed", "", chatInput{As: ryan.handle}, &managedSender)
			must(ryan, "sent", managedSender.Token, chatInput{Limit: 1}, &sentNotes)
			if len(sentNotes.Messages) != 1 || sentNotes.Messages[0].Upload == nil ||
				sentNotes.Messages[0].Attachment == nil || *sentNotes.Messages[0].Attachment != attachment {
				t.Fatalf("fresh binding could not recover the upload: %+v", sentNotes)
			}
			transfer.MessageID = sentNotes.Messages[0].MessageID
			uploadID = sentNotes.Messages[0].Upload.ID
			var before transferStatus
			must(ryan, "file-status", managedSender.Token, chatInput{MessageID: transfer.MessageID, PartCount: 1}, &before)
			if len(before.Parts) != 1 || before.Parts[0].Status != "unsubmitted" || before.Parts[0].Attachment != nil {
				t.Fatalf("missing part appeared delivered: %+v", before)
			}
			continue
		}
		var resumed struct{ MessageID string }
		must(ryan, "file-part", managedSender.Token, chatInput{To: nick.handle, ID: uploadID, File: part}, &resumed)
		if resumed != transfer {
			t.Fatal("resuming from sent history used a different logical upload")
		}
	}
	if err := call(ryan, "message-status", managedSender.Token, chatInput{
		MessageID: chatFileOperation(transfer.MessageID, 0, 0),
	}, nil); err == "" {
		t.Fatal("the inline status tool accepted a file-part operation")
	}
	var fileInbox inbox
	must(nick, "wait", nickSender.Token, chatInput{After: reverseAnswer.Messages[0].ID, WaitSeconds: 10}, &fileInbox)
	if len(fileInbox.Messages) != 1 || fileInbox.Messages[0].MessageID != transfer.MessageID ||
		fileInbox.Messages[0].Attachment == nil || *fileInbox.Messages[0].Attachment != attachment {
		t.Fatalf("file did not appear as one complete message: %+v", fileInbox)
	}
	must(ryan, "sent", managedSender.Token, chatInput{Limit: 1}, &sentNotes)
	if len(sentNotes.Messages) != 1 || sentNotes.Messages[0].MessageID != transfer.MessageID ||
		sentNotes.Messages[0].Attachment == nil || *sentNotes.Messages[0].Attachment != attachment ||
		sentNotes.NextBefore != transfer.MessageID {
		t.Fatalf("multipart send did not produce one pageable attachment record: %+v", sentNotes)
	}
	must(ryan, "sent", managedSender.Token, chatInput{Limit: 32, Before: sentNotes.NextBefore}, &sentNotes)
	if slices.ContainsFunc(sentNotes.Messages, func(note chatSentRecord) bool { return note.MessageID == transfer.MessageID }) {
		t.Fatal("the same attachment appeared again on the older page")
	}
	var receivedFile bytes.Buffer
	for offset := int64(0); offset < attachment.Size; {
		var part struct {
			Data       []byte
			NextOffset int64
		}
		must(nick, "read-file", nickSender.Token, chatInput{MessageID: fileInbox.Messages[0].ID, Offset: offset}, &part)
		if part.NextOffset <= offset {
			t.Fatal("file read did not advance")
		}
		receivedFile.Write(part.Data)
		offset = part.NextOffset
	}
	if !bytes.Equal(receivedFile.Bytes(), contents) {
		t.Fatal("file content changed across relay delivery")
	}
	var confirmed transferStatus
	proofDeadline := time.Now().Add(5 * time.Second)
	for {
		must(ryan, "file-status", managedSender.Token, chatInput{MessageID: transfer.MessageID, PartCount: last + 1}, &confirmed)
		var proofIndex int64 = -1
		for _, part := range confirmed.Parts {
			if part.Attachment != nil {
				if *part.Attachment != attachment || part.Status != "completed" {
					t.Fatalf("invalid attachment receipt: %+v", part)
				}
				proofIndex = part.Index
			}
		}
		if proofIndex >= 0 {
			break
		}
		if time.Now().After(proofDeadline) || !wait(ctx, 100*time.Millisecond) {
			t.Fatal("sender could not verify recipient publication")
		}
	}
	replyBytes := []byte("Large reply attachment, page one.")
	replyHash := sha256.Sum256(replyBytes)
	replyPart := &actions.ChatFilePart{ChatAttachment: actions.ChatAttachment{Name: "answer.txt", Size: int64(len(replyBytes)), SHA256: hex.EncodeToString(replyHash[:])}, Data: replyBytes}
	must(nick, "file-part", nickSender.Token, chatInput{To: ryan.handle, ID: "reply-file", ReplyTo: fileInbox.Messages[0].ID, File: replyPart}, nil)
	var fileReply inbox
	must(ryan, "wait", managedSender.Token, chatInput{ReplyTo: transfer.MessageID, WaitSeconds: 10}, &fileReply)
	if len(fileReply.Messages) != 1 || fileReply.Messages[0].Attachment == nil ||
		fileReply.Messages[0].Attachment.Name != "answer.txt" || fileReply.Messages[0].ReplyTo != transfer.MessageID {
		t.Fatalf("file reply did not retain correlation: %+v", fileReply)
	}
	nickSession, err := nick.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	nick.must(t, ctx, "/tray/grant", input{
		Handle: ryan.handle, Resource: "chat-" + key(nickSession.User+"\x00"+nickSession.Device),
		Capability: actions.ChatAction, MaxUses: 1, Approval: "auto",
	}, nil)
	var refusal struct {
		Code, Action, Peer string
		Available          []string
		ExpiresAt          time.Time
		MaxUses, Used      int
	}
	errText := call(ryan, "send", managedSender.Token, chatInput{To: nick.handle, Text: "after allowance", ID: "exhausted-chat", ExpectReply: true}, &refusal)
	if !strings.Contains(errText, "chat.message grant is exhausted") || refusal.Code != "grant-exhausted" ||
		refusal.Action != actions.ChatAction || refusal.Peer != nick.handle || refusal.MaxUses != 1 || refusal.Used < 1 ||
		refusal.ExpiresAt.IsZero() || !slices.Equal(refusal.Available, []string{actions.ChatFileAction}) {
		t.Fatalf("expected a specific exhausted grant error with file availability, got %q %+v", errText, refusal)
	}
	must(nick, "unbind-managed", "", chatInput{As: nick.handle}, nil)

	// The device renews its standing mailbox after being offline beyond the
	// old expiry. Fast-forward both durable records with the helper stopped.
	var persistent struct{ KeepPaired bool }
	must(nick, "bind-managed", "", chatInput{As: nick.handle, AllowFrom: ryan.handle,
		Anchor: nick.run, AnswerMessages: true, AnswerTextAttachments: true, KeepPaired: true}, &persistent)
	if !persistent.KeepPaired {
		t.Fatal("persistent pairing was not reported")
	}
	var exportBinding struct{ Token string }
	must(nick, "connect-managed", "", chatInput{As: nick.handle}, &exportBinding)
	exportPath := filepath.Join(t.TempDir(), "resumed.bin")
	exportRequest := chatInput{MessageID: fileInbox.Messages[0].ID, SavePath: exportPath, BatchBytes: partSize}
	var export actions.ChatFileExport
	must(nick, "export-file", exportBinding.Token, exportRequest, &export)
	if export.Complete || export.NextOffset != partSize || export.VerifiedBytes != 0 {
		t.Fatalf("unexpected initial export checkpoint: %+v", export)
	}
	if _, err := os.Stat(exportPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("export destination appeared before verification: %v", err)
	}
	nick.agent.Close()
	nick.agent.mu.Lock()
	paired := *nick.agent.policy.ManagedChat
	legacyPolicy := localPolicy{Pins: nick.agent.policy.Pins}
	nick.agent.mu.Unlock()
	// Simulate the older helper overwriting policy well before expiry. The
	// authenticated relay must confirm the original window before delivery.
	if err := save(nick.agent.policyPath(nickSession.User), legacyPolicy); err != nil {
		t.Fatal(err)
	}
	nick.agent, err = New(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nick.agent.Close)
	nick.api = nick.agent.Handler()
	nick.waitOnline(t, ctx)
	nick.agent.mu.Lock()
	current, resourceCount, grantCount := nick.agent.policy.ManagedChat, len(nick.agent.policy.Resources), len(nick.agent.policy.Grants)
	nick.agent.mu.Unlock()
	if current == nil || current.PairingID != paired.PairingID || current.Anchor != paired.Anchor ||
		current.After != paired.After || current.TurnsSettled != paired.TurnsSettled ||
		!current.ExpiresAt.Equal(paired.ExpiresAt) || !current.WindowStartsAt.Equal(paired.WindowStartsAt) || resourceCount != 1 || grantCount != 2 {
		t.Fatalf("existing receiver or its window was not restored: %+v, resources %d, grants %d", current, resourceCount, grantCount)
	}
	nick.agent.Close()
	expired := time.Now().UTC().Add(-time.Minute)
	db, err := pgxpool.New(ctx, pilot.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(ctx, `UPDATE mp_grants SET expires_at=$2,used=max_uses WHERE resource=$1`, paired.Resource, expired); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE mp_grant_limits SET expires_at=$2,used=max_uses WHERE resource=$1`, paired.Resource, expired); err != nil {
		t.Fatal(err)
	}
	if err := nick.agent.saveChatPairing(nickSession, &paired, control.ChatPairingWindow{
		StartsAt: expired.Add(-24 * time.Hour), ExpiresAt: expired,
	}); err != nil {
		t.Fatal(err)
	}
	paired.TurnsSettled = managedChatTurnLimit
	if err := nick.agent.setManagedChat(nickSession, &paired); err != nil {
		t.Fatal(err)
	}
	// A pre-pilot helper rewrites the general policy without the AC Chat
	// receiver, mailbox resource, or grants. Only the checkpoint survives.
	if err := save(nick.agent.policyPath(nickSession.User), legacyPolicy); err != nil {
		t.Fatal(err)
	}
	nick.agent, err = New(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nick.agent.Close)
	nick.api = nick.agent.Handler()
	nick.waitOnline(t, ctx)
	for {
		nick.agent.mu.Lock()
		current := nick.agent.policy.ManagedChat
		nick.agent.mu.Unlock()
		if current != nil && current.ExpiresAt.After(expired.Add(time.Hour)) {
			if current.PairingID != paired.PairingID || current.Anchor != paired.Anchor ||
				current.After != paired.After || current.TurnsSettled != 0 {
				t.Fatalf("unexpected renewed pairing: %+v", current)
			}
			break
		}
		if !wait(ctx, 100*time.Millisecond) {
			t.Fatal("persistent pairing failed to renew")
		}
	}
	must(nick, "connect-managed", "", chatInput{As: nick.handle}, &exportBinding)
	must(nick, "export-file", exportBinding.Token, exportRequest, &export)
	if export.NextOffset != 2*partSize {
		t.Fatalf("restarted helper did not resume the export: %+v", export)
	}
	exportRequest.BatchBytes = 1 << 20
	must(nick, "export-file", exportBinding.Token, exportRequest, &export)
	exported, exportErr := os.ReadFile(exportPath)
	if !export.Complete || !export.Verified || export.SHA256 != attachment.SHA256 || exportErr != nil || !bytes.Equal(exported, contents) {
		t.Fatalf("restarted export was not published intact: %+v, %v", export, exportErr)
	}
	var renewedQuestion struct{ MessageID string }
	must(ryan, "send", managedSender.Token, chatInput{To: nick.handle,
		Text: "What is six times seven?", ID: "renewed-pairing-question"}, &renewedQuestion)
	var renewedAnswer inbox
	must(ryan, "wait", managedSender.Token, chatInput{WaitSeconds: 10, ReplyTo: renewedQuestion.MessageID}, &renewedAnswer)
	if len(renewedAnswer.Messages) != 1 || renewedAnswer.Messages[0].Text != "42" {
		t.Fatalf("renewed receiver did not reply: %+v", renewedAnswer)
	}
	ryanTurnsBeforeThread := ryan.workspaceStarts.Load()
	var threadedQuestion struct{ MessageID string }
	must(ryan, "reply", managedSender.Token, chatInput{MessageID: renewedAnswer.Messages[0].ID,
		Text: "What is one more?", ExpectReply: true}, &threadedQuestion)
	var threadedAnswer inbox
	must(ryan, "wait", managedSender.Token, chatInput{ReplyTo: threadedQuestion.MessageID, WaitSeconds: 10}, &threadedAnswer)
	if len(threadedAnswer.Messages) != 1 || threadedAnswer.Messages[0].Text != "43" || threadedAnswer.Messages[0].ExpectReply {
		t.Fatalf("threaded inline question lost its prior answer: %+v", threadedAnswer)
	}
	threadedBytes := []byte("What is one more again?")
	threadedDigest := sha256.Sum256(threadedBytes)
	part := &actions.ChatFilePart{ChatAttachment: actions.ChatAttachment{Name: "question.txt",
		Size: int64(len(threadedBytes)), SHA256: hex.EncodeToString(threadedDigest[:])},
		Data: threadedBytes, ExpectReply: true}
	var threadedFile struct{ MessageID string }
	must(ryan, "file-part", managedSender.Token, chatInput{To: nick.handle, ID: "threaded-file-question",
		ReplyTo: threadedAnswer.Messages[0].ID, File: part}, &threadedFile)
	var threadedFileAnswer inbox
	must(ryan, "wait", managedSender.Token, chatInput{ReplyTo: threadedFile.MessageID, WaitSeconds: 10}, &threadedFileAnswer)
	if len(threadedFileAnswer.Messages) != 1 || threadedFileAnswer.Messages[0].Text != "44" || threadedFileAnswer.Messages[0].ExpectReply {
		t.Fatalf("threaded file question lost its prior answer: %+v", threadedFileAnswer)
	}
	var threadedInbox inbox
	must(nick, "inbox-managed", "", chatInput{As: nick.handle}, &threadedInbox)
	for _, expected := range []struct{ question, parent string }{
		{threadedQuestion.MessageID, renewedAnswer.Messages[0].MessageID},
		{threadedFile.MessageID, threadedAnswer.Messages[0].MessageID},
	} {
		marked := false
		for _, note := range threadedInbox.Messages {
			marked = marked || (note.MessageID == expected.question && note.ReplyTo == expected.parent && note.ExpectReply)
		}
		if !marked {
			t.Fatal("the inbound thread lost its parent edge or explicit request flag")
		}
	}
	if ryan.workspaceStarts.Load() != ryanTurnsBeforeThread {
		t.Fatal("receiving an automatic answer triggered another automatic turn")
	}
	var multibyteQuestion struct{ MessageID string }
	must(ryan, "send", managedSender.Token, chatInput{To: nick.handle, ID: "managed-multibyte-answer",
		Text: "Reply with the multibyte sample."}, &multibyteQuestion)
	var multibyteReply inbox
	must(ryan, "wait", managedSender.Token, chatInput{ReplyTo: multibyteQuestion.MessageID, WaitSeconds: 10}, &multibyteReply)
	if len(multibyteReply.Messages) != 1 || multibyteReply.Messages[0].Attachment == nil ||
		multibyteReply.Messages[0].ReplyTo != multibyteQuestion.MessageID {
		t.Fatalf("managed multibyte attachment reply missing: %+v", multibyteReply)
	}
	var multibyteBody struct{ Data []byte }
	must(ryan, "read-file", managedSender.Token, chatInput{MessageID: multibyteReply.Messages[0].ID}, &multibyteBody)
	if string(multibyteBody.Data) != strings.Repeat("🌐", 1300) {
		t.Fatalf("managed multibyte reply changed: received %d bytes", len(multibyteBody.Data))
	}
	// A file-backed answer supplies context even after the receiving device
	// helper restarts. The ordinary sent history exposes just its metadata.
	nick.agent.Close()
	nick.agent, err = New(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nick.agent.Close)
	nick.api = nick.agent.Handler()
	nick.waitOnline(t, ctx)
	var managedHistory struct{ Messages []chatSentRecord }
	must(nick, "connect-managed", "", chatInput{As: nick.handle}, &exportBinding)
	must(nick, "sent", exportBinding.Token, chatInput{Limit: 8}, &managedHistory)
	var recordedFile bool
	for _, record := range managedHistory.Messages {
		if record.MessageID == multibyteReply.Messages[0].MessageID {
			recordedFile = record.Text == "" && record.Attachment != nil &&
				*record.Attachment == *multibyteReply.Messages[0].Attachment
		}
	}
	if !recordedFile {
		t.Fatal("the file reply was missing or exposed its body in sent history")
	}
	var fileAnswerQuestion struct{ MessageID string }
	must(ryan, "reply", managedSender.Token, chatInput{MessageID: multibyteReply.Messages[0].ID,
		Text: "How many globes were in that reply?", ExpectReply: true}, &fileAnswerQuestion)
	var fileAnswerFollowUp inbox
	must(ryan, "wait", managedSender.Token, chatInput{ReplyTo: fileAnswerQuestion.MessageID, WaitSeconds: 10}, &fileAnswerFollowUp)
	if len(fileAnswerFollowUp.Messages) != 1 || fileAnswerFollowUp.Messages[0].Text != "1300" ||
		fileAnswerFollowUp.Messages[0].ExpectReply {
		t.Fatalf("threaded follow-up lost the retained UTF-8 answer: %+v", fileAnswerFollowUp)
	}
	ryanSession, err := ryan.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ryan.must(t, ctx, "/tray/revoke", input{
		ID: grantID(ownerChatResource(ryanSession), nickSession.User, actions.ChatFileAction),
	}, nil)
	var blockedFile, laterNote struct{ MessageID string }
	must(ryan, "send", managedSender.Token, chatInput{To: nick.handle, ID: "managed-file-grant-removed",
		Text: "Reply with the multibyte sample."}, &blockedFile)
	must(ryan, "send", managedSender.Token, chatInput{To: nick.handle, ID: "managed-note-after-file-grant",
		Text: "What is six times seven?"}, &laterNote)
	var laterAnswer inbox
	must(ryan, "wait", managedSender.Token, chatInput{ReplyTo: laterNote.MessageID, WaitSeconds: 10}, &laterAnswer)
	if len(laterAnswer.Messages) != 1 || laterAnswer.Messages[0].Text != "42" {
		t.Fatalf("a refused file reply blocked the next question: %+v", laterAnswer)
	}
	var notice inbox
	must(ryan, "wait", managedSender.Token, chatInput{ReplyTo: blockedFile.MessageID}, &notice)
	if len(notice.Messages) != 1 || !notice.Messages[0].DeliveryOnly || notice.Messages[0].Attachment != nil ||
		!strings.Contains(notice.Messages[0].Text, "file delivery is unavailable") {
		t.Fatalf("missing correlated file-grant notice: %+v", notice)
	}
	// Short responses can use the independently granted file path when
	// the requester's inline return grant is revoked.
	ryan.must(t, ctx, "/tray/grant", input{Resource: ownerChatResource(ryanSession), Handle: nick.handle,
		Capability: actions.ChatFileAction, Approval: "auto", ExpiresAt: time.Now().Add(time.Hour)}, nil)
	ryan.must(t, ctx, "/tray/revoke", input{
		ID: grantID(ownerChatResource(ryanSession), nickSession.User, actions.ChatAction),
	}, nil)
	var failedOverQuestion, failedOverStatus struct{ MessageID string }
	must(ryan, "send", managedSender.Token, chatInput{To: nick.handle, ID: "managed-inline-fallback",
		Text: "What is six times seven?"}, &failedOverQuestion)
	must(ryan, "send", managedSender.Token, chatInput{To: nick.handle, ID: "managed-status-file-fallback",
		Text: "Could you try the failing fixture?"}, &failedOverStatus)
	for _, item := range []struct{ source, body string }{
		{failedOverQuestion.MessageID, "42"},
		{failedOverStatus.MessageID, "The managed reply could not complete. Your message is available in the AC Inbox for a manual reply."},
	} {
		var failedOver inbox
		must(ryan, "wait", managedSender.Token, chatInput{ReplyTo: item.source, WaitSeconds: 10}, &failedOver)
		if len(failedOver.Messages) != 1 || failedOver.Messages[0].Attachment == nil ||
			failedOver.Messages[0].Attachment.Name != "message.txt" || failedOver.Messages[0].ExpectReply ||
			failedOver.Messages[0].ReplyTo != item.source {
			t.Fatalf("missing correlated fallback attachment: %+v", failedOver)
		}
		var body struct{ Data []byte }
		must(ryan, "read-file", managedSender.Token, chatInput{MessageID: failedOver.Messages[0].ID}, &body)
		if string(body.Data) != item.body {
			t.Fatalf("fallback attachment changed: %q", body.Data)
		}
	}
	ryan.must(t, ctx, "/tray/grant", input{Resource: ownerChatResource(ryanSession), Handle: nick.handle,
		Capability: actions.ChatAction, Approval: "auto", ExpiresAt: time.Now().Add(time.Hour)}, nil)
	nick.agent.Close()
	nick.agent, err = New(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nick.agent.Close)
	nick.api = nick.agent.Handler()
	nick.waitOnline(t, ctx)
	nickSession, err = nick.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var fallbackRequests struct{ Messages []actions.ChatNote }
	must(nick, "inbox-managed", "", chatInput{As: nick.handle}, &fallbackRequests)
	requestIndex := slices.IndexFunc(fallbackRequests.Messages, func(note actions.ChatNote) bool { return note.MessageID == failedOverQuestion.MessageID })
	if requestIndex < 0 {
		t.Fatal("fallback request is missing")
	}
	fallbackRequest := fallbackRequests.Messages[requestIndex]
	binding := chatBinding{resource: ownerChatResource(nickSession), peer: ryanSession.User, peerHandle: ryan.handle}
	retry := chatInput{To: ryan.handle, ID: "reply-" + fallbackRequest.ID, Text: "42"}
	if !nick.agent.sendManagedChatText(ctx, nickSession, binding, fallbackRequest, retry) {
		t.Fatal("failed to retry the attachment after restoring the inline grant and restarting")
	}
	var replayedFallback inbox
	must(ryan, "wait", managedSender.Token, chatInput{ReplyTo: fallbackRequest.MessageID}, &replayedFallback)
	if len(replayedFallback.Messages) != 1 || replayedFallback.Messages[0].Attachment == nil ||
		replayedFallback.Messages[0].MessageID != inlineChatReplyID(binding.resource, retry.ID) {
		t.Fatalf("restoring inline access changed the replayed attachment: %+v", replayedFallback)
	}

	must(nick, "unbind-managed", "", chatInput{As: nick.handle}, nil)
	nickSession, err = nick.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var refused statusError
	if err := nick.agent.changeChatPairing(ctx, nickSession, paired, http.MethodPost, nil); !errors.As(err, &refused) || refused.code != http.StatusNotFound {
		t.Fatalf("renewal after explicit stop did not fail closed: %v", err)
	}
	// A stale local checkpoint is insufficient to revive a revoked relay grant.
	if err := save(nick.agent.chatCheckpointPath(nickSession), &paired); err != nil {
		t.Fatal(err)
	}
	if err := nick.agent.recoverManagedChatPolicy(ctx, nickSession); err != nil {
		t.Fatal(err)
	}
	if current, err := nick.agent.readChatCheckpoint(nickSession); err != nil || current != nil {
		t.Fatalf("revoked managed receiver survived recovery: %+v, %v", current, err)
	}
	errText = call(ryan, "send", managedSender.Token, chatInput{To: nick.handle, Text: "after stop", ID: "stopped-chat"}, nil)
	if !strings.Contains(errText, "has not granted you") {
		t.Fatalf("peer could still send after stop: %q", errText)
	}

	// Reopening an interactive mailbox can attach an MCP process without
	// creating a managed worker. A delayed stop targets only the old pairing.
	must(nick, "bind", "", chatInput{As: nick.handle, AllowFrom: ryan.handle, KeepPaired: true}, nil)
	var staleStop struct{ Revoked bool }
	if err := nick.agent.changeChatPairing(ctx, nickSession, paired, http.MethodDelete, &staleStop); err != nil || staleStop.Revoked {
		t.Fatalf("stale stop affected the replacement pairing: %+v %v", staleStop, err)
	}
	var reopened struct {
		KeepPaired                bool
		Token, ReceiveMode, After string
	}
	must(nick, "connect-managed", "", chatInput{As: nick.handle}, &reopened)
	if !reopened.KeepPaired || reopened.ReceiveMode != "tool-wait" || reopened.Token == "" {
		t.Fatalf("reopened mailbox lost interactive mode: %+v", reopened)
	}
	var interactiveNote struct{ MessageID string }
	must(ryan, "send", managedSender.Token, chatInput{To: nick.handle, Text: "new interactive note", ID: "reopened-chat"}, &interactiveNote)
	var interactiveInbox inbox
	must(nick, "wait", reopened.Token, chatInput{After: reopened.After, WaitSeconds: 5}, &interactiveInbox)
	if len(interactiveInbox.Messages) != 1 || interactiveInbox.Messages[0].MessageID != interactiveNote.MessageID {
		t.Fatalf("reopened mailbox did not receive: %+v", interactiveInbox)
	}

	// An expired submission can be replaced without changing the logical file
	// or weakening the current grant. Hold the receiver offline during setup.
	nick.agent.Close()
	retryBytes := []byte("One file, even after the relay attempt expires.")
	retryDigest := sha256.Sum256(retryBytes)
	retryPart := &actions.ChatFilePart{ChatAttachment: actions.ChatAttachment{
		Name: "retried.txt", Size: int64(len(retryBytes)), SHA256: hex.EncodeToString(retryDigest[:]),
	}, Data: retryBytes}
	retryInput := chatInput{To: nick.handle, ID: "expired-file-part", File: retryPart}
	var firstAttempt struct {
		MessageID  string
		Submission struct{ ID string }
	}
	must(ryan, "file-part", managedSender.Token, retryInput, &firstAttempt)
	retryInput.Attempt = 1
	if errText = call(ryan, "file-part", managedSender.Token, retryInput, nil); !strings.Contains(errText, "Only expired or uncertain") {
		t.Fatalf("a pending part was allowed a new relay operation: %q", errText)
	}
	tag, err := db.Exec(ctx, `UPDATE mp_children SET status='expired' WHERE parent=$1 AND status='pending'`, firstAttempt.Submission.ID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("could not expire exactly one test submission: %v", err)
	}
	var beforeRetry struct {
		Parts []struct {
			Status    string
			Retryable bool
		}
	}
	must(ryan, "file-status", managedSender.Token, chatInput{MessageID: firstAttempt.MessageID, PartCount: 1}, &beforeRetry)
	if len(beforeRetry.Parts) != 1 || !beforeRetry.Parts[0].Retryable || beforeRetry.Parts[0].Status != "expired" {
		t.Fatalf("expired part was not identified for retry: %+v", beforeRetry)
	}
	altered := *retryPart
	altered.Data = bytes.Clone(retryBytes)
	altered.Data[0] ^= 1
	retryInput.File = &altered
	if errText = call(ryan, "file-part", managedSender.Token, retryInput, nil); !strings.Contains(errText, "original bytes and recipient") {
		t.Fatalf("a retry accepted changed content: %q", errText)
	}
	retryInput.File = retryPart
	retried, duplicate := firstAttempt, firstAttempt
	must(ryan, "file-part", managedSender.Token, retryInput, &retried)
	must(ryan, "file-part", managedSender.Token, retryInput, &duplicate)
	if retried.MessageID != firstAttempt.MessageID || retried.Submission.ID == firstAttempt.Submission.ID || duplicate != retried {
		t.Fatalf("retry did not preserve the logical file and its new stable operation: %+v %+v", retried, duplicate)
	}
	nick.agent, err = New(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nick.agent.Close)
	nick.api = nick.agent.Handler()
	nick.waitOnline(t, ctx)
	must(nick, "connect-managed", "", chatInput{As: nick.handle}, &reopened)
	var retryInbox inbox
	must(nick, "wait", reopened.Token, chatInput{After: interactiveInbox.Messages[0].ID, WaitSeconds: 10}, &retryInbox)
	if len(retryInbox.Messages) != 1 || retryInbox.Messages[0].MessageID != firstAttempt.MessageID ||
		retryInbox.Messages[0].Attachment == nil || *retryInbox.Messages[0].Attachment != retryPart.ChatAttachment {
		t.Fatalf("restarted peer did not receive exactly one attachment: %+v", retryInbox)
	}
	var retryProof transferStatus
	retryDeadline := time.Now().Add(5 * time.Second)
	for {
		must(ryan, "file-status", managedSender.Token, chatInput{MessageID: retried.MessageID, PartCount: 1, Attempt: 1}, &retryProof)
		if len(retryProof.Parts) == 1 && retryProof.Parts[0].Attachment != nil && *retryProof.Parts[0].Attachment == retryPart.ChatAttachment {
			break
		}
		if time.Now().After(retryDeadline) || !wait(ctx, 100*time.Millisecond) {
			t.Fatalf("retried attachment lacked a signed publication receipt: %+v", retryProof)
		}
	}

	// A peer can mark a text file for a reply, but the recipient's inline
	// answer setting alone does not allow automatic attachment processing.
	must(nick, "bind-managed", "", chatInput{As: nick.handle, AllowFrom: ryan.handle, Anchor: nick.run,
		AnswerMessages: true, KeepPaired: true}, nil)
	beforeOptIn := nick.workspaceStarts.Load()
	unarmedBytes := []byte("What is six times seven?")
	unarmedDigest := sha256.Sum256(unarmedBytes)
	var unarmed struct{ MessageID string }
	must(ryan, "file-part", managedSender.Token, chatInput{To: nick.handle, ID: "unarmed-question",
		File: &actions.ChatFilePart{ChatAttachment: actions.ChatAttachment{
			Name: "question.txt", Size: int64(len(unarmedBytes)), SHA256: hex.EncodeToString(unarmedDigest[:]),
		}, ExpectReply: true, Data: unarmedBytes}}, &unarmed)
	var incoming inbox
	deadline = time.Now().Add(5 * time.Second)
	for {
		must(nick, "inbox-managed", "", chatInput{As: nick.handle}, &incoming)
		if notes := incoming.Messages; len(notes) > 0 && notes[len(notes)-1].MessageID == unarmed.MessageID {
			break
		}
		if time.Now().After(deadline) || !wait(ctx, 100*time.Millisecond) {
			t.Fatal("marked attachment was not retained for manual handling")
		}
	}
	var marker struct{ MessageID string }
	must(ryan, "send", managedSender.Token, chatInput{To: nick.handle, Text: string(unarmedBytes), ID: "after-unarmed"}, &marker)
	var markerAnswer inbox
	must(ryan, "wait", managedSender.Token, chatInput{WaitSeconds: 10, ReplyTo: marker.MessageID}, &markerAnswer)
	if len(markerAnswer.Messages) != 1 || nick.workspaceStarts.Load() != beforeOptIn+1 {
		t.Fatal("an attachment started a turn without the recipient's opt-in")
	}

	// A verified multi-part UTF-8 question can reach a fresh managed
	// text-only turn in either direction, without an open receiving chat.
	must(ryan, "bind-managed", "", chatInput{As: ryan.handle, AllowFrom: nick.handle, Anchor: ryan.run,
		AnswerMessages: true, AnswerTextAttachments: true}, nil)
	must(nick, "bind-managed", "", chatInput{As: nick.handle, AllowFrom: ryan.handle, Anchor: nick.run,
		AnswerMessages: true, AnswerTextAttachments: true, KeepPaired: true}, nil)
	must(ryan, "connect-managed", "", chatInput{As: ryan.handle}, &managedSender)
	must(nick, "connect-managed", "", chatInput{As: nick.handle}, &nickSender)
	// An explicitly marked short question uses the independently granted file
	// action when inline delivery is unavailable. A retry after restoration
	// must still address the same attachment instead of starting a second turn.
	ryan.must(t, ctx, "/tray/revoke", input{
		ID: grantID(ownerChatResource(ryanSession), nickSession.User, actions.ChatAction),
	}, nil)
	fileQuestion := chatInput{To: ryan.handle, ID: "short-question-file-fallback", Text: "What is six times seven?",
		ExpectReply: true, Topic: "Fixture calculations"}
	type questionSubmission struct {
		MessageID, Fallback string
		Attachment          *actions.ChatAttachment
		Submission          struct{ ID string }
	}
	var originalQuestion questionSubmission
	must(nick, "send", nickSender.Token, fileQuestion, &originalQuestion)
	if originalQuestion.Fallback != actions.ChatFileAction || originalQuestion.Attachment == nil ||
		originalQuestion.Attachment.Size != int64(len(fileQuestion.Text)) || originalQuestion.MessageID == "" ||
		originalQuestion.Submission.ID == "" {
		t.Fatalf("missing short question fallback: %+v", originalQuestion)
	}
	var fileQuestionAnswer inbox
	must(nick, "wait", nickSender.Token, chatInput{ReplyTo: originalQuestion.MessageID, WaitSeconds: 10}, &fileQuestionAnswer)
	if len(fileQuestionAnswer.Messages) != 1 || fileQuestionAnswer.Messages[0].Text != "42" ||
		fileQuestionAnswer.Messages[0].Topic == nil || fileQuestionAnswer.Messages[0].Topic.Name != fileQuestion.Topic {
		t.Fatalf("attachment question did not get a correlated managed reply in its topic: %+v", fileQuestionAnswer)
	}
	ryan.must(t, ctx, "/tray/grant", input{Resource: ownerChatResource(ryanSession), Handle: nick.handle,
		Capability: actions.ChatAction, Approval: "auto", ExpiresAt: time.Now().Add(time.Hour)}, nil)
	var repeatedQuestion questionSubmission
	must(nick, "send", nickSender.Token, fileQuestion, &repeatedQuestion)
	if repeatedQuestion.MessageID != originalQuestion.MessageID || repeatedQuestion.Fallback != actions.ChatFileAction ||
		repeatedQuestion.Attachment == nil || *repeatedQuestion.Attachment != *originalQuestion.Attachment ||
		repeatedQuestion.Submission != originalQuestion.Submission {
		t.Fatalf("restoring the inline grant changed the retry route: %+v", repeatedQuestion)
	}
	retryCompleted := fileQuestion
	retryCompleted.Attempt = 1
	retryCompleted.ExpectedSHA256 = originalQuestion.Attachment.SHA256
	if err := call(nick, "send", nickSender.Token, retryCompleted, nil); !strings.Contains(err, "Only expired or uncertain") {
		t.Fatalf("a verified file was eligible for a fresh submission attempt: %q", err)
	}
	fileQuestion.Text = "How does ice float?"
	if err := call(nick, "send", nickSender.Token, fileQuestion, nil); err == "" {
		t.Fatal("a changed question reused the ID of a submitted attachment")
	}
	questionBody := []byte(maximumManagedQuestion())
	var sharedTopicID string
	for _, direction := range []struct {
		from, to *pilotPeer
		token    string
	}{{ryan, nick, managedSender.Token}, {nick, ryan, nickSender.Token}} {
		before := direction.to.workspaceStarts.Load()
		invalid := []byte{0xff, 0x00}
		digest := sha256.Sum256(invalid)
		binary := &actions.ChatFilePart{ChatAttachment: actions.ChatAttachment{
			Name: "binary.dat", Size: int64(len(invalid)), SHA256: hex.EncodeToString(digest[:]),
		}, ExpectReply: true, Data: invalid}
		must(direction.from, "file-part", direction.token, chatInput{To: direction.to.handle,
			ID: "marked-binary", File: binary}, nil)
		sendAttachmentQuestion := func(id string, contents []byte) string {
			t.Helper()
			digest := sha256.Sum256(contents)
			var result struct{ MessageID string }
			for index := 0; index*partSize < len(contents); index++ {
				part := &actions.ChatFilePart{ChatAttachment: actions.ChatAttachment{
					Name: "question.txt", Size: int64(len(contents)), SHA256: hex.EncodeToString(digest[:]),
				}, ExpectReply: true, Index: int64(index),
					Data: contents[index*partSize : min((index+1)*partSize, len(contents))]}
				must(direction.from, "file-part", direction.token,
					chatInput{To: direction.to.handle, ID: id, File: part, Topic: "Fixture calculations"}, &result)
			}
			return result.MessageID
		}
		exceedsLimit := append(bytes.Clone(questionBody), '\n')
		manualQuestion := sendAttachmentQuestion("manual-attachment-question", exceedsLimit)
		var manual inbox
		must(direction.from, "wait", direction.token, chatInput{WaitSeconds: 10, ReplyTo: manualQuestion}, &manual)
		if len(manual.Messages) != 1 || !manual.Messages[0].DeliveryOnly || manual.Messages[0].ExpectReply ||
			manual.Messages[0].ReplyTo != manualQuestion || manual.Messages[0].Text != managedChatAttachmentReview ||
			manual.Messages[0].Topic == nil || manual.Messages[0].Topic.Name != "Fixture calculations" ||
			direction.to.workspaceStarts.Load() != before {
			t.Fatalf("oversized attachment did not get a correlated Inbox status without a provider turn: %+v", manual)
		}
		latestManual := sendAttachmentQuestion("manual-attachment-question", exceedsLimit)
		if latestManual != manualQuestion {
			t.Fatal("retry changed the attachment question's identity")
		}
		var afterReplay inbox
		must(direction.from, "wait", direction.token, chatInput{ReplyTo: manualQuestion}, &afterReplay)
		if len(afterReplay.Messages) != 1 || afterReplay.Messages[0].ID != manual.Messages[0].ID {
			t.Fatalf("attachment replay returned another manual-reply status: %+v", afterReplay)
		}
		longQuestion := sendAttachmentQuestion("long-question", questionBody)
		var longAnswer inbox
		must(direction.from, "wait", direction.token, chatInput{WaitSeconds: 10, ReplyTo: longQuestion}, &longAnswer)
		if len(longAnswer.Messages) != 1 || longAnswer.Messages[0].Text != "56" ||
			longAnswer.Messages[0].ReplyTo != longQuestion || direction.to.workspaceStarts.Load() != before+1 {
			t.Fatalf("expected one correlated text-only answer and no binary turn: %+v", longAnswer)
		}
		topic := longAnswer.Messages[0].Topic
		if topic == nil || topic.Name != "Fixture calculations" || topic.ID == "" {
			t.Fatalf("managed answer lost its named topic: %+v", topic)
		}
		if sharedTopicID != "" && topic.ID != sharedTopicID {
			t.Fatalf("opposite sends used different topic IDs: %s and %s", sharedTopicID, topic.ID)
		}
		sharedTopicID = topic.ID
		var fileProof struct{ Parts []chatFilePartStatus }
		must(direction.from, "file-status", direction.token, chatInput{MessageID: longQuestion,
			PartCount: (len(questionBody) + partSize - 1) / partSize}, &fileProof)
		verified := false
		for _, part := range fileProof.Parts {
			if part.Status == "completed" && part.Attachment != nil && actions.SameChatTopic(part.Topic, topic) {
				verified = true
			}
		}
		if !verified {
			t.Fatalf("signed multipart receipt lost the topic: %+v", fileProof)
		}
	}

	// A failed model turn gives the requesting agent a terminal status in
	// the same thread. It cannot start a reciprocal turn or block later work.
	var failureQuestion, followingQuestion struct{ MessageID string }
	beforeFailure := ryan.workspaceStarts.Load()
	must(ryan, "send", managedSender.Token, chatInput{To: nick.handle, ID: "managed-failure",
		Text: "Could you try the failing fixture?", Topic: "fixture   CALCULATIONS"}, &failureQuestion)
	var failureStatus inbox
	must(ryan, "wait", managedSender.Token, chatInput{ReplyTo: failureQuestion.MessageID, WaitSeconds: 10}, &failureStatus)
	if len(failureStatus.Messages) != 1 || !failureStatus.Messages[0].DeliveryOnly ||
		failureStatus.Messages[0].ReplyTo != failureQuestion.MessageID ||
		failureStatus.Messages[0].Text != "The managed reply could not complete. Your message is available in the AC Inbox for a manual reply." {
		t.Fatalf("the sender did not receive a safe correlated failure status: %+v", failureStatus)
	}
	namedStatus := failureStatus.Messages[0].Topic
	if namedStatus == nil || namedStatus.ID != sharedTopicID {
		t.Fatalf("case and spacing changed the topic or the managed status lost it: %+v", namedStatus)
	}
	var namedProof inboxReceipt
	must(ryan, "message-status", managedSender.Token, chatInput{MessageID: failureQuestion.MessageID}, &namedProof)
	if !namedProof.DeliveryVerified || !actions.SameChatTopic(namedProof.Topic, namedStatus) {
		t.Fatalf("signed inline receipt lost the topic: %+v", namedProof)
	}
	must(ryan, "reply", managedSender.Token, chatInput{MessageID: failureStatus.Messages[0].ID,
		ReplyID: "question-after-managed-failure", Text: "What is six times seven?", ExpectReply: true}, &followingQuestion)
	var followingAnswer inbox
	must(ryan, "wait", managedSender.Token, chatInput{ReplyTo: followingQuestion.MessageID, WaitSeconds: 10}, &followingAnswer)
	if len(followingAnswer.Messages) != 1 || followingAnswer.Messages[0].Text != "42" ||
		followingAnswer.Messages[0].ReplyTo != followingQuestion.MessageID ||
		!actions.SameChatTopic(followingAnswer.Messages[0].Topic, namedStatus) || ryan.workspaceStarts.Load() != beforeFailure {
		t.Fatalf("failure handling blocked a later question or started a reciprocal turn: %+v", followingAnswer)
	}

	// Expand the live mailbox past its retained tail, then reply to a note
	// from before the managed receiver was armed.
	var latestHistoryNote struct{ MessageID string }
	for index := 0; index < 18; index++ {
		must(ryan, "send", managedSender.Token, chatInput{To: nick.handle, Text: "history fixture",
			ID: fmt.Sprintf("history-note-%d", index), DeliveryOnly: true}, &latestHistoryNote)
	}
	archivedTargetID := previous.Messages[0].ID
	historyDeadline := time.Now().Add(10 * time.Second)
	for {
		var current inbox
		must(nick, "inbox-managed", "", chatInput{As: nick.handle}, &current)
		if messages := current.Messages; len(messages) > 0 && messages[len(messages)-1].MessageID == latestHistoryNote.MessageID {
			break
		}
		if time.Now().After(historyDeadline) || !wait(ctx, 100*time.Millisecond) {
			t.Fatal("history fixture did not advance beyond the live inbox")
		}
	}
	var page struct {
		From, NextBefore string
		Messages         []actions.ChatNote
	}
	must(nick, "history", nickSender.Token, chatInput{Limit: 32}, &page)
	if page.From != ryan.handle || page.NextBefore == "" {
		t.Fatal("older history was not offered to the bound peer")
	}
	must(nick, "history", nickSender.Token, chatInput{Limit: 32, Before: page.NextBefore}, &page)
	if !slices.ContainsFunc(page.Messages, func(m actions.ChatNote) bool { return m.ID == archivedTargetID }) {
		t.Fatal("the prior note was not included on the older page")
	}
	must(nick, "reply", nickSender.Token, chatInput{MessageID: archivedTargetID, Text: "Archived reply still works"}, nil)
	var archiveReply inbox
	must(ryan, "wait", managedSender.Token, chatInput{WaitSeconds: 10, ReplyTo: previous.Messages[0].MessageID}, &archiveReply)
	if len(archiveReply.Messages) != 1 || archiveReply.Messages[0].Text != "Archived reply still works" {
		t.Fatalf("a reply to the archived note did not correlate: %+v", archiveReply)
	}

	// Continue the conversation through a reply to a reply, then attach a
	// file to the next hop. Each hop should target its immediate parent.
	var followup struct{ MessageID string }
	must(ryan, "reply", managedSender.Token, chatInput{
		MessageID: archiveReply.Messages[0].ID, Text: "Thanks. Please keep this in the same thread.",
	}, &followup)
	var receivedFollowup inbox
	must(nick, "wait", nickSender.Token, chatInput{WaitSeconds: 10, ReplyTo: archiveReply.Messages[0].MessageID}, &receivedFollowup)
	if len(receivedFollowup.Messages) != 1 || receivedFollowup.Messages[0].MessageID != followup.MessageID ||
		receivedFollowup.Messages[0].Text != "Thanks. Please keep this in the same thread." {
		t.Fatalf("a follow-up did not correlate to the previous reply: %+v", receivedFollowup)
	}
	must(nick, "file-part", nickSender.Token, chatInput{
		To: ryan.handle, ID: "followup-file", ReplyTo: receivedFollowup.Messages[0].ID, File: replyPart,
	}, nil)
	var followupFile inbox
	must(ryan, "wait", managedSender.Token, chatInput{WaitSeconds: 10, ReplyTo: followup.MessageID}, &followupFile)
	if len(followupFile.Messages) != 1 || followupFile.Messages[0].Attachment == nil ||
		followupFile.Messages[0].Attachment.SHA256 != replyPart.SHA256 {
		t.Fatalf("the attachment did not correlate to the follow-up: %+v", followupFile)
	}

	// Independent children can share a parent even when their bytes match.
	// A retry, including from an older client using the legacy path, keeps
	// its original operation and appears only once.
	parent := archiveReply.Messages[0]
	children := map[string]bool{followup.MessageID: false}
	for _, template := range []chatInput{
		{MessageID: parent.ID, Text: "Separate note"},
		{ID: "sibling-file", To: nick.handle, ReplyTo: parent.ID, File: replyPart},
	} {
		verb := "reply"
		if template.File != nil {
			verb = "file-part"
		}
		for i := range 2 {
			child := template
			child.ReplyID = fmt.Sprintf("%s-%d", verb, i)
			var first, replay struct{ MessageID string }
			must(ryan, verb, managedSender.Token, child, &first)
			must(ryan, verb, managedSender.Token, child, &replay)
			if _, exists := children[first.MessageID]; exists || first.MessageID == "" || first != replay {
				t.Fatalf("reply identity collided or changed on retry: %s", verb)
			}
			children[first.MessageID] = child.File != nil
			if child.File != nil {
				var sent outbox
				must(ryan, "sent", managedSender.Token, chatInput{Limit: 1}, &sent)
				expected := chatUpload{ID: child.ID, ReplyTo: child.ReplyTo, ReplyID: child.ReplyID}
				if len(sent.Messages) != 1 || sent.Messages[0].MessageID != first.MessageID ||
					sent.Messages[0].Upload == nil || *sent.Messages[0].Upload != expected {
					t.Fatalf("a separate attachment reply lost its resume inputs: %+v", sent)
				}
			}
		}
	}
	conflicting := chatInput{MessageID: parent.ID, ReplyID: "reply-0", Text: "Different content with the same identity"}
	if err := call(ryan, "reply", managedSender.Token, conflicting, nil); err == "" {
		t.Fatal("a changed reply reused an existing reply identity")
	}
	crossRoute := chatInput{ID: "sibling-file", To: nick.handle, ReplyTo: parent.ID, ReplyID: "reply-0", File: replyPart}
	if err := call(ryan, "file-part", managedSender.Token, crossRoute, nil); err == "" {
		t.Fatal("the same logical reply crossed routes with a different payload")
	}
	must(ryan, "reply", managedSender.Token, chatInput{
		MessageID: parent.ID, Text: "Thanks. Please keep this in the same thread.",
	}, &resend)
	if resend.MessageID != followup.MessageID {
		t.Fatal("legacy replies changed identity")
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		var siblings inbox
		must(nick, "wait", nickSender.Token, chatInput{ReplyTo: parent.MessageID}, &siblings)
		seen := map[string]bool{}
		for _, note := range siblings.Messages {
			isFile, exists := children[note.MessageID]
			if !exists || seen[note.MessageID] || (note.Attachment != nil) != isFile || note.ReplyTo != parent.MessageID {
				t.Fatalf("incorrect sibling reply: %+v", note)
			}
			seen[note.MessageID] = true
		}
		if len(seen) == len(children) {
			break
		}
		if time.Now().After(deadline) || !wait(ctx, 100*time.Millisecond) {
			t.Fatalf("not all distinct replies arrived: received %d of %d", len(seen), len(children))
		}
	}

	// With the receiver offline, queue a full file batch before a short note.
	// Open a private relay lease without starting the receive loop, so the
	// first batch proves the note can advance while the upload keeps moving.
	nickSession, err = nick.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	nick.agent.Close()
	const batchParts = 32
	bulk := bytes.Repeat([]byte{0x61}, batchParts*partSize)
	bulkHash := sha256.Sum256(bulk)
	for index := 0; index < batchParts; index++ {
		part := &actions.ChatFilePart{ChatAttachment: actions.ChatAttachment{
			Name: "file-backlog.bin", Size: int64(len(bulk)), SHA256: hex.EncodeToString(bulkHash[:]),
		}, Index: int64(index), Data: bulk[index*partSize : (index+1)*partSize]}
		must(ryan, "file-part", managedSender.Token, chatInput{To: nick.handle, ID: "file-backlog", File: part}, nil)
	}
	var quickNote struct {
		Submission struct{ ID string }
	}
	must(ryan, "send", managedSender.Token, chatInput{To: nick.handle, Text: "While the file is arriving", ID: "quick-note", DeliveryOnly: true}, &quickNote)
	var lease control.Lease
	if err := nick.agent.remote(ctx, nickSession, http.MethodPost, "/v1/session", nil, &lease); err != nil {
		t.Fatal(err)
	}
	var nextBatch struct{ Children []control.Child }
	poll := "/v1/inbox?generation=" + strconv.FormatInt(lease.Generation, 10) + "&session=" + url.QueryEscape(lease.Session)
	if err := nick.agent.remote(ctx, nickSession, http.MethodGet, poll, nil, &nextBatch); err != nil {
		t.Fatal(err)
	}
	if len(nextBatch.Children) != batchParts || nextBatch.Children[0].Parent != quickNote.Submission.ID {
		t.Fatalf("short AC Chat note did not reach the front of the file-heavy batch (got %d children)", len(nextBatch.Children))
	}
	for _, child := range nextBatch.Children[1:] {
		if child.Action != actions.ChatFileAction {
			t.Fatal("the rest of the batch should still advance the queued file")
		}
	}

}

func TestChatMessageStatusRequiresMatchingMailboxProof(t *testing.T) {
	resources := []control.Resource{{
		ID: "chat-recipient", Handle: "sam", Kind: "agent", Actions: []string{actions.ChatAction},
	}}
	a := newRequester(t, resources, false, func(child control.Child, _ json.RawMessage) any {
		// Even a valid peer signature cannot prove a different inbox item.
		return map[string]any{"status": "completed", "messageId": key(child.Sender + "\x00different-child")}
	})
	session := a.creds.Session
	binding := chatBinding{
		user: session.User, device: session.Device, resource: "chat-local", peer: resources[0].Owner,
		peerHandle: "sam", token: newID(), expires: time.Now().Add(time.Hour),
	}
	a.chat = binding
	const id = "proof-mismatch-note"
	sent, err := a.sendChat(t.Context(), session, binding, chatInput{To: "sam", ID: id, Text: "Checking delivery"}, "")
	if err != nil {
		t.Fatal(err)
	}
	messageID := sent.(map[string]any)["messageId"].(string)
	result, err := a.chatMessageStatus(t.Context(), session, binding, messageID)
	if err != nil {
		t.Fatal(err)
	}
	status := result.(map[string]any)
	if status["status"] != "unverified" || status["deliveryVerified"] != false || status["inboxId"] != nil {
		t.Fatalf("incorrect receipt was accepted: %+v", status)
	}
}

func TestChatFileStatusReadsIndependentPartReceiptsConcurrently(t *testing.T) {
	const partCount = 5
	body := make([]byte, partCount*(32<<10))
	sum := sha256.Sum256(body)
	attachment := actions.ChatAttachment{Name: "receipt-test.txt", Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
	resources := []control.Resource{{
		ID: "chat-recipient", Handle: "sam", Kind: "agent", Actions: []string{actions.ChatFileAction},
	}}
	a := newRequester(t, resources, false, func(_ control.Child, raw json.RawMessage) any {
		var part actions.ChatFilePart
		if err := json.Unmarshal(raw, &part); err != nil {
			t.Fatal(err)
		}
		proof := map[string]any{"status": "completed", "messageId": part.MessageID}
		if part.Index == 1 {
			proof["attachment"] = part.ChatAttachment
		}
		return proof
	})
	session := a.creds.Session
	binding := chatBinding{user: session.User, device: session.Device, resource: "chat-local", peer: resources[0].Owner,
		peerHandle: "sam", token: newID(), expires: time.Now().Add(time.Hour)}
	a.chat = binding
	messageID := ""
	for i := range partCount {
		const partBytes = 32 << 10
		part := actions.ChatFilePart{ChatAttachment: attachment, Index: int64(i), Data: body[i*partBytes : (i+1)*partBytes]}
		result, err := a.chatOperation(t.Context(), session, binding, "file-part", chatInput{To: "sam", ID: "receipt-test", File: &part})
		if err != nil {
			t.Fatal(err)
		}
		messageID = result.(map[string]any)["messageId"].(string)
	}

	entered := make(chan struct{}, partCount)
	release := make(chan struct{})
	relay := a.http.Transport.(relayTransport)
	a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/submissions/") {
			entered <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		relay.ServeHTTP(w, r)
	})}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type receiptPage struct {
		payload any
		err     error
	}
	done := make(chan receiptPage, 1)
	go func() {
		result, err := a.chatFileStatus(ctx, session, binding, chatInput{MessageID: messageID, PartCount: partCount})
		done <- receiptPage{result, err}
	}()
	for range 4 {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("independent receipt lookups did not overlap")
		}
	}
	select {
	case <-entered:
		t.Fatal("more than four lookups started before the first returned")
	default:
	}
	close(release)
	var page receiptPage
	select {
	case page = <-done:
	case <-ctx.Done():
		t.Fatal("receipt page did not finish")
	}
	if page.err != nil {
		t.Fatal(page.err)
	}
	parts := page.payload.(map[string]any)["parts"].([]chatFilePartStatus)
	for i, part := range parts {
		if part.Index != int64(i) || part.Status != "completed" || (part.Attachment != nil) != (i == 1) {
			t.Fatalf("out-of-order or incorrect receipt at %d: %+v", i, part)
		}
	}
	if *parts[1].Attachment != attachment {
		t.Fatal("the signed publication metadata did not reach the caller")
	}
}

func TestManagedThrottleDoesNotBlockIndependentTopic(t *testing.T) {
	pilot := testpilot.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	ryan := startPeerWithConfig(t, ctx, pilot, 0, "alice", func(cfg *Config) { cfg.managedChatRetryDelay = 8 * time.Second })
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
		if out != nil {
			data := envelope.Data
			if envelope.Error != "" {
				data = res.Body.Bytes()
			}
			if err := json.Unmarshal(data, out); err != nil {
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

	ryan.managedChat.Store(true)
	nick.managedChat.Store(true)
	must(ryan, "bind-managed", "", chatInput{As: ryan.handle, AllowFrom: nick.handle, Anchor: ryan.run, AnswerMessages: true, KeepPaired: true}, nil)
	must(nick, "bind-managed", "", chatInput{As: nick.handle, AllowFrom: ryan.handle, Anchor: nick.run, KeepPaired: true}, nil)
	var sender struct{ Token string }
	must(nick, "connect-managed", "", chatInput{As: nick.handle}, &sender)
	const topic = "Rate limit fixture"
	send := func(id, topic, text string) string {
		var submission struct{ MessageID string }
		must(nick, "send", sender.Token, chatInput{To: ryan.handle, Text: text, ID: id, Topic: topic, ExpectReply: true}, &submission)
		return submission.MessageID
	}
	waitReply := func(parent, topic string) actions.ChatNote {
		t.Helper()
		var result struct{ Messages []actions.ChatNote }
		must(nick, "wait", sender.Token, chatInput{ReplyTo: parent, WaitSeconds: 10}, &result)
		if len(result.Messages) != 1 || result.Messages[0].ReplyTo != parent || result.Messages[0].Topic == nil || result.Messages[0].Topic.Name != topic {
			t.Fatalf("missing one correlated original topic result: %+v", result)
		}
		return result.Messages[0]
	}
	limited := send("throttled", topic, "Rate-limit this fixture question.")
	var retry managedChatRetry
	for end := time.Now().Add(10 * time.Second); ; {
		ryan.agent.mu.Lock()
		var found *managedChatRetry
		if len(ryan.agent.policy.ManagedChat.Retries) > 0 {
			found = &ryan.agent.policy.ManagedChat.Retries[0]
		}
		if found != nil {
			retry = *found
		}
		ryan.agent.mu.Unlock()
		if retry.InboxID != "" {
			break
		}
		if time.Now().After(end) || !wait(ctx, 50*time.Millisecond) {
			t.Fatal("rate-limit retry was not saved")
		}
	}
	if !retry.NotBefore.After(time.Now()) {
		t.Fatal("retry did not wait")
	}
	const independentTopic = "Independent question"
	same := send("same-behind-retry", topic, "What is six times seven?")
	independent := send("independent-fast", independentTopic, "What is six times seven?")
	fast := waitReply(independent, independentTopic)
	if fast.Text != "42" || !fast.ReceivedAt.Before(retry.NotBefore) {
		t.Fatalf("independent topic did not complete during the first topic's delay: %+v", fast)
	}
	var behind struct{ Messages []actions.ChatNote }
	must(nick, "wait", sender.Token, chatInput{ReplyTo: same}, &behind)
	if len(behind.Messages) != 0 {
		t.Fatal("the newer question overtook the backed-off question in the same topic")
	}
	var before struct{ Messages []actions.ChatNote }
	must(nick, "wait", sender.Token, chatInput{ReplyTo: limited}, &before)
	if len(before.Messages) != 0 {
		t.Fatal("receiver sent an early terminal answer")
	}
	cfg := ryan.agent.cfg
	ryan.agent.Close()
	newHelper, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(newHelper.Close)
	ryan.agent, ryan.api = newHelper, newHelper.Handler()
	ryan.waitOnline(t, ctx)
	ryan.agent.mu.Lock()
	found := ryan.agent.policy.ManagedChat.retryFor(retry.InboxID)
	ryan.agent.mu.Unlock()
	if found == nil || found.InboxID != retry.InboxID || !found.NotBefore.Equal(retry.NotBefore) {
		t.Fatalf("restart changed the retry schedule: %+v", found)
	}
	reply := waitReply(limited, topic)
	if reply.DeliveryOnly || reply.Text != "42" || reply.ReceivedAt.Before(retry.NotBefore) {
		t.Fatalf("retry did not honor its schedule or reply correlation: %+v", reply)
	}
	var proof struct {
		InboxID          string
		DeliveryVerified bool
	}
	must(nick, "message-status", sender.Token, chatInput{MessageID: limited}, &proof)
	if !proof.DeliveryVerified || proof.InboxID != retry.InboxID {
		t.Fatalf("reply was retried against a different original delivery: %+v", proof)
	}
	again := waitReply(limited, topic)
	if again.ID != reply.ID {
		t.Fatal("retry produced a second reply")
	}
	follow := waitReply(same, topic)
	if follow.Text != "42" || follow.ReceivedAt.Before(reply.ReceivedAt) {
		t.Fatal("same-topic order was lost")
	}
	if got := ryan.workspaceStarts.Load(); got != 4 {
		t.Fatalf("expected one retry and one turn per other question, got %d turns", got)
	}
	t.Log("an independent topic answered during backoff, and restart preserved the retry and same-topic ordering")

	// Set up the boundary directly so the fixture needs no extra provider
	// turns or larger messages to exercise a partially used window.
	exhausted := func() managedChat {
		t.Helper()
		ryan.agent.managedChatMu.Lock()
		defer ryan.agent.managedChatMu.Unlock()
		ryan.agent.mu.Lock()
		receiver := ryan.agent.policy.ManagedChat.clone()
		session := ryan.agent.creds.Session
		ryan.agent.mu.Unlock()
		if receiver.After == "" || len(receiver.Pending) != 0 || len(receiver.Retries) != 0 {
			t.Fatalf("previous replies did not settle: %+v", receiver)
		}
		receiver.TurnsSettled = managedChatTurnLimit
		if err := ryan.agent.setManagedChat(session, &receiver); err != nil {
			t.Fatal(err)
		}
		return receiver
	}()
	last := send("allowance-spent", topic, "Can you answer this question in the next window?")
	status := waitReply(last, topic)
	if !status.DeliveryOnly || status.Text != managedChatAllowanceReview {
		t.Fatalf("missing delivery-only allowance status: %+v", status)
	}
	var reader struct{ Token string }
	must(ryan, "connect-managed", "", chatInput{As: ryan.handle}, &reader)
	for end := time.Now().Add(10 * time.Second); ; {
		must(ryan, "message-status", reader.Token, chatInput{MessageID: status.MessageID}, &proof)
		if proof.DeliveryVerified && proof.InboxID == status.ID {
			break
		}
		if time.Now().After(end) || !wait(ctx, 50*time.Millisecond) {
			t.Fatalf("allowance status did not reach a signed mailbox commit: %+v", proof)
		}
	}
	must(nick, "message-status", sender.Token, chatInput{MessageID: last}, &proof)
	if !proof.DeliveryVerified || proof.InboxID == "" {
		t.Fatalf("original question did not reach the owner Inbox: %+v", proof)
	}
	originalInboxID := proof.InboxID

	// Simulate interruption between publishing the status and persisting
	// the new mailbox cursor, then restart the reporting helper.
	ryan.agent.Close()
	ryan.agent.mu.Lock()
	session := ryan.agent.creds.Session
	ryan.agent.mu.Unlock()
	if err := ryan.agent.setManagedChat(session, &exhausted); err != nil {
		t.Fatal(err)
	}
	newHelper, err = New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(newHelper.Close)
	ryan.agent, ryan.api = newHelper, newHelper.Handler()
	ryan.waitOnline(t, ctx)
	for end := time.Now().Add(10 * time.Second); ; {
		ryan.agent.mu.Lock()
		settled := ryan.agent.policy.ManagedChat.After
		ryan.agent.mu.Unlock()
		if settled == originalInboxID {
			break
		}
		if time.Now().After(end) || !wait(ctx, 50*time.Millisecond) {
			t.Fatal("replayed status did not settle the original question")
		}
	}
	if again := waitReply(last, topic); again.ID != status.ID {
		t.Fatalf("allowance replay changed its status identity: %+v", again)
	}
	if got := ryan.workspaceStarts.Load(); got != 4 {
		t.Fatalf("allowance status reserved a provider turn: %d starts", got)
	}
	t.Log("an exhausted receiver returned one correlated signed status without another provider turn, including after restart")
}
