package device

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/testpilot"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestManagedPagedQuestionRespectsPairingAllowance(t *testing.T) {
	note := actions.ChatNote{
		ID: "question", Question: "Read both pages", ExpectReply: true,
		Attachment: &actions.ChatAttachment{Name: "notes.txt", Size: 128},
	}
	receiver := managedChat{AnswerTextAttachments: true, TurnsSettled: managedChatTurnLimit}
	pages := managedPageParameters{threshold: 64}
	if _, status, paged := managedChatNoteContent(actions.Config{}, receiver, note, pages); paged || status != managedChatAllowanceReview {
		t.Fatalf("exhausted pairing: paged=%t status=%q", paged, status)
	}
	receiver.Pending = []string{note.ID}
	if _, status, paged := managedChatNoteContent(actions.Config{}, receiver, note, pages); !paged || status != "" {
		t.Fatalf("reserved question: paged=%t status=%q", paged, status)
	}
	receiver.Pending = nil
	receiver.FriendClient = "codex"
	if _, status, paged := managedChatNoteContent(actions.Config{}, receiver, note, pages); !paged || status != "" {
		t.Fatalf("friend receiver: paged=%t status=%q", paged, status)
	}
}

func TestPlainManagedPageEvidenceKeepsMatchingSourceBeyondOpening(t *testing.T) {
	opening := "Return the crate color and dock number.\n"
	if evidence := plainManagedPageEvidence(opening, nil, 0, opening); len(evidence) != 0 {
		t.Fatalf("the verified opening competed with source excerpts: %+v", evidence)
	}
	const color = "Crate color is Azure."
	atBoundary := plainManagedPageEvidence(opening, nil, 0, opening+color)
	if len(atBoundary) != 1 || atBoundary[0].Text != color || atBoundary[0].Offset != int64(len(opening)) {
		t.Fatalf("source text immediately following the opening was lost: %+v", atBoundary)
	}
	const laterOffset = 1024
	earlier := plainManagedPageEvidence(opening, nil, laterOffset, color)
	carried := plainManagedPageEvidence(opening, earlier, 3072, "Administrative separator.")
	if len(carried) != 1 || carried[0].Text != color || carried[0].Offset != laterOffset {
		t.Fatalf("earlier verified source did not survive another page: %+v", carried)
	}
}

func TestManagedPageEvidenceKeepsVerbatimContextWithinLongParagraph(t *testing.T) {
	const offset = int64(1024)
	const fact = "Azure is the crate color."
	page := "\t  " + strings.Repeat("Café du Port reviewed the registry. ", 8) +
		fact + " " + strings.Repeat("🚢 The transfer stayed on schedule. ", 8)
	opening := "What is the crate color?\n\nCafé du Port reviewed the registry."
	got := plainManagedPageEvidence(opening, nil, offset, page)
	if len(got) != 1 || !strings.Contains(got[0].Text, fact) {
		t.Fatalf("the long paragraph lost its matching fact: %+v", got)
	}
	start := got[0].Offset - offset
	end := start + int64(len(got[0].Text))
	if start <= 0 || end > int64(len(page)) || got[0].Text != page[start:end] ||
		len(got[0].Text) > maxManagedPageExcerptBytes || !utf8.ValidString(got[0].Text) {
		t.Fatalf("the excerpt did not identify the exact bounded source range: %+v", got[0])
	}
	if again := collectManagedPageEvidence("What is the crate color?", got, offset, page); len(again) != 1 {
		t.Fatalf("the repeated verified match duplicated its excerpt: %+v", again)
	}
}

func TestRevokingPagedReplyRetiresItsCursor(t *testing.T) {
	pilot := testpilot.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	ryan := startPeerWithConfig(t, ctx, pilot, 0, "alice", func(cfg *Config) { cfg.managedChatRetryDelay = 8 * time.Second; cfg.managedPageFixtureBytes = 256 })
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
	must(ryan, "bind-managed", "", chatInput{As: ryan.handle, AllowFrom: nick.handle, Anchor: ryan.run, AnswerMessages: true, AnswerTextAttachments: true, KeepPaired: true}, nil)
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
	body := []byte("A=14" + strings.Repeat(" ", 252) + "B=28")
	digest := sha256.Sum256(body)
	var submitted struct{ MessageID string }
	part := &actions.ChatFilePart{ChatAttachment: actions.ChatAttachment{Name: "data.txt", Size: int64(len(body)), SHA256: hex.EncodeToString(digest[:])},
		Data: body, ExpectReply: true, Question: "Paged scheduling fixture"}
	must(nick, "file-part", sender.Token, chatInput{To: ryan.handle, ID: "paged-throttle", Topic: topic, File: part}, &submitted)
	limited := submitted.MessageID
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
	recipientSession, err := ryan.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ryan.agent.mu.Lock()
	priorPair := ryan.agent.policy.ManagedChat.clone()
	ryan.agent.mu.Unlock()
	scope := managedPageScope(ryan.agent.localConfig(recipientSession).StateDir, priorPair)
	cursors, err := os.ReadDir(scope)
	if err != nil || len(cursors) != 1 || ryan.workspaceStarts.Load() != 2 {
		t.Fatalf("expected one saved cursor after first and throttled final page: %v %v", cursors, err)
	}
	must(ryan, "unbind-managed", "", chatInput{As: ryan.handle}, nil)
	if _, err := os.Stat(scope); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("revoked pairing left model notes in the old cursor: %v", err)
	}
	cfg := ryan.agent.cfg
	ryan.agent.Close()
	helper, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(helper.Close)
	ryan.agent, ryan.api = helper, helper.Handler()
	ryan.waitOnline(t, ctx)
	ryan.agent.mu.Lock()
	restored := ryan.agent.policy.ManagedChat
	ryan.agent.mu.Unlock()
	if restored != nil {
		t.Fatal("revoked receiver returned after restart")
	}
	must(ryan, "bind-managed", "", chatInput{As: ryan.handle, AllowFrom: nick.handle, Anchor: ryan.run,
		AnswerMessages: true, AnswerTextAttachments: true, KeepPaired: true}, nil)
	ryan.agent.mu.Lock()
	replacement := ryan.agent.policy.ManagedChat.clone()
	ryan.agent.mu.Unlock()
	if replacement.PairingID == priorPair.PairingID || len(replacement.Retries) != 0 {
		t.Fatal("the fresh pairing inherited revoked work")
	}
	fresh := send("new-after-revoke", topic, "What is six times seven?")
	if reply := waitReply(fresh, topic); reply.Text != "42" {
		t.Fatalf("new pairing did not answer: %+v", reply)
	}
	for until := retry.NotBefore.Add(2 * time.Second); time.Now().Before(until); {
		if !wait(ctx, 75*time.Millisecond) {
			t.Fatal(ctx.Err())
		}
	}
	var old struct{ Messages []actions.ChatNote }
	must(nick, "wait", sender.Token, chatInput{ReplyTo: limited}, &old)
	if len(old.Messages) != 0 || ryan.workspaceStarts.Load() != 3 {
		t.Fatalf("revoked paged question ran under a new pairing: %+v, %d provider starts", old, ryan.workspaceStarts.Load())
	}
	var signed struct{ Parts []chatFilePartStatus }
	must(nick, "file-status", sender.Token, chatInput{MessageID: limited, PartCount: 1}, &signed)
	if len(signed.Parts) != 1 || signed.Parts[0].Attachment == nil || signed.Parts[0].QuestionSHA256 != key(part.Question) {
		t.Fatalf("revocation removed or changed the signed original delivery: %+v", signed)
	}
	t.Log("revocation removed the unfinished page cursor, survived helper restart and a fresh pairing, and preserved the signed attachment and question receipt")
}

func TestPagedThrottleSurvivesAutomaticPairingRenewal(t *testing.T) {
	pilot := testpilot.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	ryan := startPeerWithConfig(t, ctx, pilot, 0, "alice", func(cfg *Config) { cfg.managedChatRetryDelay = 12 * time.Second; cfg.managedPageFixtureBytes = 256 })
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
	must(ryan, "bind-managed", "", chatInput{As: ryan.handle, AllowFrom: nick.handle, Anchor: ryan.run, AnswerMessages: true, AnswerTextAttachments: true, KeepPaired: true}, nil)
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
		for until := time.Now().Add(22 * time.Second); ; {
			must(nick, "wait", sender.Token, chatInput{ReplyTo: parent, WaitSeconds: 4}, &result)
			if len(result.Messages) > 0 || time.Now().After(until) {
				break
			}
		}
		if len(result.Messages) != 1 || result.Messages[0].ReplyTo != parent || result.Messages[0].Topic == nil || result.Messages[0].Topic.Name != topic {
			t.Fatalf("missing one correlated original topic result: %+v", result)
		}
		return result.Messages[0]
	}
	body := []byte("A=14" + strings.Repeat(" ", 252) + "B=28")
	digest := sha256.Sum256(body)
	var submitted struct{ MessageID string }
	part := &actions.ChatFilePart{ChatAttachment: actions.ChatAttachment{Name: "data.txt", Size: int64(len(body)), SHA256: hex.EncodeToString(digest[:])},
		Data: body, ExpectReply: true, Question: "Paged scheduling fixture"}
	must(nick, "file-part", sender.Token, chatInput{To: ryan.handle, ID: "paged-throttle", Topic: topic, File: part}, &submitted)
	limited := submitted.MessageID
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
	session, err := ryan.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ryan.agent.Close()
	ryan.agent.mu.Lock()
	previous := ryan.agent.policy.ManagedChat.clone()
	ryan.agent.mu.Unlock()
	scope := managedPageScope(ryan.agent.localConfig(session).StateDir, previous)
	cursors, err := os.ReadDir(scope)
	if err != nil || len(cursors) != 1 || len(previous.SettledAhead) != 1 {
		t.Fatalf("missing saved page or independent answer before rollover: %v %v", cursors, err)
	}
	checkpoint := filepath.Join(scope, cursors[0].Name())
	saved, err := os.ReadFile(checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().UTC().Add(-time.Minute)
	db, err := pgxpool.New(ctx, pilot.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(ctx, `UPDATE mp_grants SET expires_at=$2,used=max_uses WHERE resource=$1`, previous.Resource, expiry); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `UPDATE mp_grant_limits SET expires_at=$2,used=max_uses WHERE resource=$1`, previous.Resource, expiry); err != nil {
		t.Fatal(err)
	}
	expired := previous.clone()
	if err := ryan.agent.saveChatPairing(session, &expired, control.ChatPairingWindow{
		StartsAt: expiry.Add(-24 * time.Hour), ExpiresAt: expiry,
	}); err != nil {
		t.Fatal(err)
	}

	newHelper, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(newHelper.Close)
	ryan.agent, ryan.api = newHelper, newHelper.Handler()
	ryan.waitOnline(t, ctx)
	for until := time.Now().Add(8 * time.Second); ; {
		ryan.agent.mu.Lock()
		renewed := ryan.agent.policy.ManagedChat.clone()
		ryan.agent.mu.Unlock()
		if renewed.ExpiresAt.After(expiry.Add(time.Hour)) {
			if renewed.PairingID != previous.PairingID || !renewed.WindowStartsAt.After(previous.WindowStartsAt) ||
				!slices.Contains(renewed.SettledAhead, previous.SettledAhead[0]) || renewed.retryFor(retry.InboxID) == nil {
				t.Fatalf("automatic renewal changed pairing, saved question, or independent result: %+v", renewed)
			}
			after, err := os.ReadFile(checkpoint)
			if err != nil || !bytes.Equal(after, saved) {
				t.Fatalf("renewal did not retain the exact completed page checkpoint: %v", err)
			}
			break
		}
		if time.Now().After(until) || !wait(ctx, 50*time.Millisecond) {
			t.Fatal("pairing failed to renew after restart")
		}
	}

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
	var proof struct{ Parts []chatFilePartStatus }
	must(nick, "file-status", sender.Token, chatInput{MessageID: limited, PartCount: 1}, &proof)
	if len(proof.Parts) != 1 || proof.Parts[0].Attachment == nil || proof.Parts[0].QuestionSHA256 != key(part.Question) {
		t.Fatalf("file publication did not authenticate the original question: %+v", proof)
	}

	again := waitReply(limited, topic)
	if again.ID != reply.ID {
		t.Fatal("retry produced a second reply")
	}
	follow := waitReply(same, topic)
	if follow.Text != "42" || follow.ReceivedAt.Before(reply.ReceivedAt) {
		t.Fatal("same-topic order was lost")
	}
	if got := ryan.workspaceStarts.Load(); got != 5 {
		t.Fatalf("expected three page turns and one turn per other question, got %d turns", got)
	}
	t.Log("an independent topic answered during backoff, and restart preserved the retry and same-topic ordering")
	var pages, first, retryPages int
	ryan.workspaceRuns.Range(func(key, _ any) bool {
		id, _ := key.(string)
		if strings.HasPrefix(id, "page-"+retry.InboxID+"-") {
			pages++
			if strings.HasSuffix(id, "-0") {
				first++
			}
			if strings.HasSuffix(id, "-retry") {
				retryPages++
			}
		}
		return true
	})
	if pages != 3 || first != 1 || retryPages != 1 {
		t.Fatalf("expected one earlier page, one denied attempt and one authorized retry: %d %d %d", pages, first, retryPages)
	}
	t.Log("automatic pairing renewal kept the same identity, saved page cursor, and pending retry; the original paged question then returned one signed answer")

}

func TestManagedPagingAcrossDozensOfPages(t *testing.T) {
	pilot := testpilot.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	ryan := startPeerWithConfig(t, ctx, pilot, 0, "alice", func(cfg *Config) { cfg.managedPageFixtureBytes = 64 })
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
	must(ryan, "bind-managed", "", chatInput{As: ryan.handle, AllowFrom: nick.handle, Anchor: ryan.run, AnswerMessages: true, AnswerTextAttachments: true, KeepPaired: true}, nil)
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
		for until := time.Now().Add(80 * time.Second); ; {
			must(nick, "wait", sender.Token, chatInput{ReplyTo: parent, WaitSeconds: 4}, &result)
			if len(result.Messages) > 0 || time.Now().After(until) {
				break
			}
		}

		if len(result.Messages) != 1 || result.Messages[0].ReplyTo != parent || result.Messages[0].Topic == nil || result.Messages[0].Topic.Name != topic {
			t.Fatalf("missing one correlated original topic result: %+v", result)
		}
		return result.Messages[0]
	}
	const pages = 36
	var document bytes.Buffer
	for page := 0; page < pages; page++ {
		marker := fmt.Sprintf("page=%02d", page)
		document.WriteString(marker)
		if page != pages-1 {
			document.WriteString(strings.Repeat(" ", 64-len(marker)))
		}
	}
	text := document.Bytes()
	digest := sha256.Sum256(text)
	part := &actions.ChatFilePart{ChatAttachment: actions.ChatAttachment{Name: "pages.txt", Size: int64(len(text)), SHA256: hex.EncodeToString(digest[:])},
		Data: text, Question: "Many pages fixture", ExpectReply: true}
	var submission struct{ MessageID string }
	must(nick, "file-part", sender.Token, chatInput{To: ryan.handle, ID: "many-pages", Topic: topic, File: part}, &submission)
	for until := time.Now().Add(10 * time.Second); ryan.workspaceStarts.Load() < 1; {
		if time.Now().After(until) || !wait(ctx, 50*time.Millisecond) {
			t.Fatal("first page never reached the provider fixture")
		}
	}
	const independent = "Independent quick question"
	fast := waitReply(send("quick-during-pages", independent, "What is six times seven?"), independent)
	if fast.Text != "42" || ryan.workspaceStarts.Load() >= pages+1 {
		t.Fatalf("independent topic did not finish before the document: %+v", fast)
	}
	session, err := ryan.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ryan.agent.mu.Lock()
	receiver := ryan.agent.policy.ManagedChat.clone()
	ryan.agent.mu.Unlock()
	scope := managedPageScope(ryan.agent.localConfig(session).StateDir, receiver)
	for until := time.Now().Add(25 * time.Second); ; {
		cursors, err := os.ReadDir(scope)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if len(cursors) == 1 {
			raw, err := os.ReadFile(filepath.Join(scope, cursors[0].Name()))
			if err != nil {
				t.Fatal(err)
			}
			var state managedPageCheckpoint
			if err := json.Unmarshal(raw, &state); err != nil {
				t.Fatal(err)
			}
			if state.Offset >= 7*64 && state.Offset < 18*64 {
				break
			}
		}
		if time.Now().After(until) || !wait(ctx, 50*time.Millisecond) {
			t.Fatal("intermediate page cursor did not settle")
		}
	}
	cfg := ryan.agent.cfg
	ryan.agent.Close()
	restarted, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Close)
	ryan.agent, ryan.api = restarted, restarted.Handler()
	ryan.waitOnline(t, ctx)
	reply := waitReply(submission.MessageID, topic)
	if reply.Text != "36 pages verified" || reply.DeliveryOnly || !reply.ReceivedAt.After(fast.ReceivedAt) {
		t.Fatalf("the final reply did not cover all pages: %+v", reply)
	}
	var proof struct{ DeliveryVerified bool }
	must(ryan, "connect-managed", "", chatInput{As: ryan.handle}, &sender)
	for until := time.Now().Add(8 * time.Second); ; {
		must(ryan, "message-status", sender.Token, chatInput{MessageID: reply.MessageID}, &proof)
		if proof.DeliveryVerified {
			break
		}
		if time.Now().After(until) || !wait(ctx, 50*time.Millisecond) {
			t.Fatal("final reply was not signed")
		}
	}
	seen := map[string]bool{}
	ryan.workspaceRuns.Range(func(k, _ any) bool {
		id, _ := k.(string)
		if strings.HasPrefix(id, "page-") {
			seen[id] = true
		}
		return true
	})
	if len(seen) != pages || ryan.workspaceStarts.Load() != pages+1 {
		t.Fatalf("expected exactly %d pages and one independent question, got %d pages and %d turns",
			pages, len(seen), ryan.workspaceStarts.Load())
	}
	t.Logf("validated all %d pages of a %d-byte document after a helper restart; one model turn per page, and an independent topic answered before signed completion", pages, len(text))
}

func TestManagedPagingAnswersPlainTextAndItsFollowup(t *testing.T) {
	pilot := testpilot.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	receiver := startPeerWithConfig(t, ctx, pilot, 0, "alice", func(cfg *Config) { cfg.managedPageFixtureBytes = 64 })
	sender := startPeer(t, ctx, pilot, 1, "bob", nil)
	for _, peer := range []*pilotPeer{receiver, sender} {
		peer.must(t, ctx, "/tray/login", input{Handle: peer.handle}, nil)
		peer.waitOnline(t, ctx)
		peer.managedChat.Store(true)
	}
	receiver.must(t, ctx, "/tray/request", input{Handle: sender.handle}, nil)
	sender.must(t, ctx, "/tray/accept", input{Handle: receiver.handle}, nil)

	call := func(peer *pilotPeer, verb, token string, in chatInput, out any) {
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
		peer.api.ServeHTTP(res, req)
		var envelope struct {
			OK   bool
			Data json.RawMessage
		}
		if json.Unmarshal(res.Body.Bytes(), &envelope) != nil || !envelope.OK ||
			(out != nil && json.Unmarshal(envelope.Data, out) != nil) {
			t.Fatalf("%s %s: %s", peer.handle, verb, res.Body.String())
		}
	}
	call(receiver, "bind-managed", "", chatInput{As: receiver.handle, AllowFrom: sender.handle, Anchor: receiver.run,
		AnswerMessages: true, AnswerTextAttachments: true, KeepPaired: true}, nil)
	var binding struct{ Token string }
	call(sender, "bind", "", chatInput{As: sender.handle, AllowFrom: receiver.handle, KeepPaired: true}, &binding)

	const topic = "Plain text follow-up"
	var first actions.ChatNote
	for _, test := range []struct {
		id, opening, tail, expected string
	}{
		{"plain-question", "Plain message fixture. What is the base?", "Base=42", "Base is 42."},
		{"plain-followup", "Plain message fixture. Continue the earlier answer.", "Add one.", "43."},
	} {
		text := test.opening + strings.Repeat(" ", 64-len(test.opening)) + test.tail
		digest := key(text)
		input := chatInput{To: receiver.handle, ID: test.id, Topic: topic, File: &actions.ChatFilePart{
			ChatAttachment: actions.ChatAttachment{Name: actions.ChatTextAttachmentName, Size: int64(len(text)), SHA256: digest},
			Data:           []byte(text), ExpectReply: true,
		}}
		if first.ID != "" {
			input.Topic, input.ReplyID, input.ReplyTo = "", test.id, first.ID
		}
		var sent, replay struct{ MessageID, AutomaticReply string }
		call(sender, "file-part", binding.Token, input, &sent)
		call(sender, "file-part", binding.Token, input, &replay)
		if sent.MessageID == "" || sent != replay || sent.AutomaticReply != "requires-peer-opt-in" {
			t.Fatalf("the attachment replay changed its publication or reply support: %+v %+v", sent, replay)
		}
		var waitResult struct{ Messages []actions.ChatNote }
		call(sender, "wait", binding.Token, chatInput{ReplyTo: sent.MessageID, WaitSeconds: 10}, &waitResult)
		if len(waitResult.Messages) != 1 {
			t.Fatalf("expected one correlated answer: %+v", waitResult)
		}
		answer := waitResult.Messages[0]
		if answer.Text != test.expected || answer.DeliveryOnly || answer.ReplyTo != sent.MessageID ||
			answer.Topic == nil || answer.Topic.Name != topic || (first.Topic != nil && first.Topic.ID != answer.Topic.ID) {
			t.Fatalf("wrong answer or topic: %+v", answer)
		}
		var proof struct{ Parts []chatFilePartStatus }
		call(sender, "file-status", binding.Token, chatInput{MessageID: sent.MessageID, PartCount: 1}, &proof)
		if len(proof.Parts) != 1 || proof.Parts[0].Status != "completed" || proof.Parts[0].Attachment == nil ||
			proof.Parts[0].Attachment.SHA256 != digest || proof.Parts[0].QuestionSHA256 != "" ||
			proof.Parts[0].Topic == nil || proof.Parts[0].Topic.ID != answer.Topic.ID {
			t.Fatalf("the original signed plain-text publication changed: %+v", proof)
		}
		var inbox struct{ Messages []actions.ChatNote }
		call(receiver, "inbox-managed", "", chatInput{As: receiver.handle}, &inbox)
		if !slices.ContainsFunc(inbox.Messages, func(note actions.ChatNote) bool {
			return note.MessageID == sent.MessageID && note.ReplyTo == first.MessageID && note.ExpectReply &&
				note.Question == "" && note.Attachment != nil && note.Attachment.SHA256 == digest
		}) {
			t.Fatalf("the attachment was not retained as the original incoming question: %+v", inbox)
		}
		if first.ID == "" {
			first = answer
		}
	}
	if receiver.workspaceStarts.Load() != 4 {
		t.Fatalf("expected two verified page turns per question, got %d", receiver.workspaceStarts.Load())
	}
}
