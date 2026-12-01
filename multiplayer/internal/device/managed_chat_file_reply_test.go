package device

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/testpilot"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestManagedFileReplySurvivesHelperRestartBeforePublication(t *testing.T) {
	t.Run("inline question", func(t *testing.T) { testManagedFileReplySurvivesRestart(t, false) })
	t.Run("paged question", func(t *testing.T) { testManagedFileReplySurvivesRestart(t, true) })
}

func testManagedFileReplySurvivesRestart(t *testing.T, paged bool) {
	t.Helper()
	pilot := testpilot.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	sender := startPeer(t, ctx, pilot, 0, "alice", nil)
	receiver := startPeerWithConfig(t, ctx, pilot, 1, "bob", func(cfg *Config) {
		if paged {
			cfg.managedPageFixtureBytes = 64
		}
	})
	for _, who := range []*pilotPeer{sender, receiver} {
		who.must(t, ctx, "/tray/login", input{Handle: who.handle}, nil)
		who.waitOnline(t, ctx)
		who.managedChat.Store(true)
	}
	sender.must(t, ctx, "/tray/request", input{Handle: receiver.handle}, nil)
	receiver.must(t, ctx, "/tray/accept", input{Handle: sender.handle}, nil)
	mustChat := func(who *pilotPeer, verb, token string, in chatInput, out any) {
		t.Helper()
		data, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest("POST", "/chat/"+verb, bytes.NewReader(data)).WithContext(ctx)
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		who.api.ServeHTTP(response, request)
		var envelope struct {
			Data  json.RawMessage
			Error string
		}
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || envelope.Error != "" {
			t.Fatalf("%s %s: %s (%v)", who.handle, verb, response.Body, err)
		}
		if out != nil {
			if err := json.Unmarshal(envelope.Data, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	mustChat(sender, "bind-managed", "", chatInput{As: sender.handle, AllowFrom: receiver.handle,
		Anchor: sender.run, KeepPaired: true}, nil)
	mustChat(receiver, "bind-managed", "", chatInput{As: receiver.handle, AllowFrom: sender.handle,
		Anchor: receiver.run, KeepPaired: true, AnswerMessages: true, AnswerTextAttachments: paged}, nil)
	var senderBinding struct{ Token string }
	mustChat(sender, "connect-managed", "", chatInput{As: sender.handle}, &senderBinding)
	senderSession, err := sender.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	receiverSession, err := receiver.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, pilot.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	setFileAllowance := func(exhausted bool) {
		t.Helper()
		row, err := db.Exec(ctx, `UPDATE mp_grant_limits SET used=CASE WHEN $4 THEN max_uses ELSE max_uses-1 END
			WHERE resource=$1 AND grantee=$2 AND action=$3 AND source=''`,
			ownerChatResource(senderSession), receiverSession.User, actions.ChatFileAction, exhausted)
		if err != nil || row.RowsAffected() != 1 {
			t.Fatalf("set file allowance: %v, %v", row, err)
		}
	}
	setFileAllowance(true)
	const topic = "Durable reply fixture"
	var sent struct{ MessageID string }
	expectedTurns := int32(1)
	if paged {
		expectedTurns = 3
		document := "plan=globe" + strings.Repeat(" ", 54) + "count=1300" + strings.Repeat(" ", 54) + "format=repeat"
		part := &actions.ChatFilePart{
			ChatAttachment: actions.ChatAttachment{Name: actions.ChatTextAttachmentName, Size: int64(len(document)), SHA256: key(document)},
			Data:           []byte(document), ExpectReply: true,
		}
		mustChat(sender, "file-part", senderBinding.Token, chatInput{To: receiver.handle, ID: "durable-file-question",
			Topic: topic, File: part}, &sent)
	} else {
		mustChat(sender, "send", senderBinding.Token, chatInput{To: receiver.handle, ID: "durable-file-question",
			Topic: topic, Text: "Reply with the multibyte sample.", ExpectReply: true}, &sent)
	}
	loadStages := func() []managedChatFileReply {
		t.Helper()
		receiver.agent.mu.Lock()
		defer receiver.agent.mu.Unlock()
		return receiver.agent.policy.ManagedChat.clone().FileReplies
	}
	waitForStage := func(count int) []managedChatFileReply {
		t.Helper()
		for stop := time.Now().Add(10 * time.Second); ; {
			if stages := loadStages(); len(stages) == count {
				return stages
			}
			if time.Now().After(stop) || !wait(ctx, 50*time.Millisecond) {
				t.Fatalf("wanted %d private staged file replies", count)
			}
		}
	}
	staged := waitForStage(1)[0]
	if staged.Text != strings.Repeat("🌐", 1300) || receiver.workspaceStarts.Load() != expectedTurns {
		t.Fatal("file stage did not bind the original generated answer")
	}
	var pageScope string
	if paged {
		receiver.agent.mu.Lock()
		state := receiver.agent.policy.ManagedChat.clone()
		receiver.agent.mu.Unlock()
		pageScope = managedPageScope(receiver.agent.localConfig(receiverSession).StateDir, state)
		if checkpoints, err := os.ReadDir(pageScope); err != nil || len(checkpoints) != 1 {
			t.Fatalf("expected one checkpoint while the reply was staged, got %d: %v", len(checkpoints), err)
		}
	}
	config := receiver.agent.cfg
	restart := func(cfg Config) {
		t.Helper()
		receiver.agent.Close()
		helper, err := New(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(helper.Close)
		receiver.agent, receiver.api = helper, helper.Handler()
		receiver.waitOnline(t, ctx)
	}
	withoutService := config
	withoutService.CommanderSocket = filepath.Join(t.TempDir(), "missing.sock")
	restart(withoutService)
	if actual := waitForStage(1)[0]; actual != staged {
		t.Fatalf("restart changed the staged metadata: %s != %s", actual.MessageID, staged.MessageID)
	}
	setFileAllowance(false)
	var received struct{ Messages []actions.ChatNote }
	mustChat(sender, "wait", senderBinding.Token, chatInput{ReplyTo: sent.MessageID, WaitSeconds: 10}, &received)
	if len(received.Messages) != 1 {
		t.Fatalf("expected exactly one published reply, got %d", len(received.Messages))
	}
	reply := received.Messages[0]
	if reply.ReplyTo != sent.MessageID || reply.MessageID != staged.MessageID || reply.Attachment == nil ||
		*reply.Attachment != staged.Attachment || reply.Topic == nil || reply.Topic.Name != topic {
		t.Fatalf("reply changed its identity, correlation, attachment, or topic: %+v", reply)
	}
	var body struct{ Data []byte }
	mustChat(sender, "read-file", senderBinding.Token, chatInput{MessageID: reply.ID}, &body)
	if string(body.Data) != staged.Text {
		t.Fatal("published attachment changed its bytes")
	}
	waitForStage(0)
	if paged {
		if checkpoints, err := os.ReadDir(pageScope); err != nil || len(checkpoints) != 0 {
			t.Fatalf("page checkpoint survived signed publication: %d, %v", len(checkpoints), err)
		}
	}
	var allowanceExhausted bool
	if err := db.QueryRow(ctx, `SELECT used=max_uses FROM mp_grant_limits WHERE resource=$1 AND grantee=$2 AND action=$3 AND source=''`,
		ownerChatResource(senderSession), receiverSession.User, actions.ChatFileAction).Scan(&allowanceExhausted); err != nil || !allowanceExhausted {
		t.Fatalf("the published attachment did not consume the only available file use: %v", err)
	}
	var receiverBinding struct{ Token string }
	mustChat(receiver, "connect-managed", "", chatInput{As: receiver.handle}, &receiverBinding)
	var receipt struct{ Parts []chatFilePartStatus }
	mustChat(receiver, "file-status", receiverBinding.Token, chatInput{MessageID: reply.MessageID, PartCount: 1}, &receipt)
	if len(receipt.Parts) != 1 || receipt.Parts[0].Status != "completed" || receipt.Parts[0].Attachment == nil ||
		*receipt.Parts[0].Attachment != staged.Attachment {
		t.Fatalf("private staging was retired without verified publication: %+v", receipt.Parts)
	}
	restart(config)
	var followUp struct{ MessageID string }
	mustChat(sender, "reply", senderBinding.Token, chatInput{MessageID: reply.ID,
		Text: "How many globes were in that reply?", ExpectReply: true}, &followUp)
	var answer struct{ Messages []actions.ChatNote }
	mustChat(sender, "wait", senderBinding.Token, chatInput{ReplyTo: followUp.MessageID, WaitSeconds: 10}, &answer)
	if len(answer.Messages) != 1 || answer.Messages[0].Text != "1300" || receiver.workspaceStarts.Load() != expectedTurns+1 {
		t.Fatalf("archived context or single generated turn lost after restart: %+v", answer)
	}
	mustChat(sender, "wait", senderBinding.Token, chatInput{ReplyTo: sent.MessageID}, &received)
	if len(received.Messages) != 1 || received.Messages[0].ID != reply.ID {
		t.Fatal("restart replay published a second reply")
	}
}
