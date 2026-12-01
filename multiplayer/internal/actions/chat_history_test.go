package actions

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestChatHistoryRetainsFilesAndPagesByPairedPeer(t *testing.T) {
	cfg := Config{StateDir: t.TempDir()}
	const resource = "chat-test"
	const peer = "paired-peer"
	path := chatPath(cfg, resource)
	body := []byte{0, 14, 255, 242}
	sum := sha256.Sum256(body)
	attachment := ChatFilePart{ChatAttachment: ChatAttachment{
		Name: "first.bin", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body)),
	}, MessageID: "original-file", ReplyTo: "request-file", Data: body}
	raw, _ := json.Marshal(attachment)
	if _, err := chatFilePart(t.Context(), cfg, Resource{ID: resource}, Request{Peer: peer, Payload: raw}, "", false); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		id := fmt.Sprintf("note-%02d", i)
		owner := peer
		if i == 18 {
			owner = "former-peer"
		}
		note := coordinatorNote{ID: id, MessageID: id, Peer: owner, Resource: resource, Text: id}
		if _, err := appendMailboxNote(t.Context(), path, note, false, nil, true); err != nil {
			t.Fatal(err)
		}
	}
	live, err := readMailbox(path)
	if err != nil || !live.Truncated || len(live.Messages) != 32 {
		t.Fatalf("live inbox was not bounded: %d %+v", len(live.Messages), err)
	}
	// Simulate a crash after archiving the oldest live record but before moving the live window.
	if err := archiveChatNote(path, live.Messages[0], true); err != nil {
		t.Fatal(err)
	}
	var seen []ChatNote
	cursor := ""
	for i := 0; i < 10; i++ {
		page, err := ChatHistory(t.Context(), cfg, resource, peer, cursor, 7)
		if err != nil || page.Incomplete {
			t.Fatalf("history page = %+v, err = %v", page, err)
		}
		seen = append(seen, page.Messages...)
		cursor = page.NextBefore
		if cursor == "" {
			break
		}
	}
	if len(seen) != 40 || seen[0].ID != "note-39" || seen[len(seen)-1].Attachment == nil {
		t.Fatalf("missing, duplicated or wrongly ordered history: got %d notes", len(seen))
	}
	found := make(map[string]bool)
	for _, note := range seen {
		if note.ID == "note-18" || found[note.ID] {
			t.Fatalf("duplicate or out-of-scope note %q", note.ID)
		}
		found[note.ID] = true
	}
	if _, err := ChatHistory(t.Context(), cfg, resource, peer, "note-18", 7); !errors.Is(err, ErrDenied) {
		t.Fatalf("another peer’s cursor was accepted: %v", err)
	}
	fileID := seen[len(seen)-1].ID
	reply, err := ChatInbox(t.Context(), cfg, resource, peer, "", "request-file", 0)
	if err != nil || len(reply.Messages) != 1 || reply.Messages[0].ID != fileID || reply.Messages[0].Attachment == nil {
		t.Fatalf("correlated wait lost the archived attachment: %+v %v", reply, err)
	}
	for _, scope := range []struct {
		peer  string
		after string
	}{{"former-peer", ""}, {peer, live.Messages[0].ID}} {
		reply, err := ChatInbox(t.Context(), cfg, resource, scope.peer, scope.after, "request-file", 0)
		if err != nil || len(reply.Messages) != 0 {
			t.Fatalf("correlated wait crossed its peer or live cursor: %+v %v", reply, err)
		}
	}
	result, err := ReadChatFile(t.Context(), cfg, resource, peer, fileID, 0)
	if err != nil || !bytes.Equal(result.(map[string]any)["data"].([]byte), body) {
		t.Fatalf("archived attachment was not readable: %+v %v", result, err)
	}
	if _, err := FindChatNote(t.Context(), cfg, resource, "former-peer", fileID); !errors.Is(err, ErrDenied) {
		t.Fatalf("former peer could access the archived file: %v", err)
	}
}

func TestChatHistoryReportsPriorEviction(t *testing.T) {
	cfg := Config{StateDir: t.TempDir()}
	path := chatPath(cfg, "chat-test")
	legacy := coordinatorMailbox{Truncated: true}
	for i := 0; i < 32; i++ {
		id := fmt.Sprintf("legacy-%02d", i)
		legacy.Messages = append(legacy.Messages, coordinatorNote{ID: id, Peer: "peer", Resource: "chat-test",
			Text: id, MessageID: id, ReceivedAt: time.Unix(int64(i+1), 0).UTC()})
	}
	if err := privateDir(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	if err := save(path, legacy); err != nil {
		t.Fatal(err)
	}
	newNote := coordinatorNote{ID: "new-note", Text: "new", MessageID: "new-note", Peer: "peer", Resource: "chat-test"}
	if _, err := appendMailboxNote(t.Context(), path, newNote, false, nil, true); err != nil {
		t.Fatal(err)
	}
	page, err := ChatHistory(t.Context(), cfg, "chat-test", "peer", "", 32)
	if err != nil || !page.Incomplete || len(page.Messages) != 32 || page.NextBefore == "" {
		t.Fatalf("legacy history loss was not reported: %+v %v", page, err)
	}
}

func TestChatInboxResumesAfterAnArchivedCursor(t *testing.T) {
	cfg := Config{StateDir: t.TempDir()}
	const resource, peer = "chat-test", "paired-peer"
	path := chatPath(cfg, resource)
	var want []string
	var enrolledAt time.Time
	var firstEnrolled int
	for i := range 80 {
		if i == 5 {
			enrolledAt, firstEnrolled = time.Now().UTC(), len(want)
		}
		id := fmt.Sprintf("message-%02d", i)
		owner := peer
		if i%10 == 1 {
			owner = "other-peer"
		} else if i > 0 {
			want = append(want, id)
		}
		note := coordinatorNote{ID: id, MessageID: id, Peer: owner, Resource: resource, Text: id}
		if _, err := appendMailboxNote(t.Context(), path, note, false, nil, true); err != nil {
			t.Fatal(err)
		}
	}
	live, err := readMailbox(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := archiveChatNote(path, live.Messages[0], true); err != nil {
		t.Fatal(err)
	}
	after := "message-00"
	var seen []string
	for len(seen) < len(want) {
		page, err := ChatInbox(t.Context(), cfg, resource, peer, after, "", 0)
		if err != nil || page.Truncated || len(page.Messages) == 0 || len(page.Messages) > chatHistoryPageLimit {
			t.Fatalf("unexpected catch-up page: %+v, %v", page, err)
		}
		for _, msg := range page.Messages {
			seen = append(seen, msg.ID)
			after = msg.ID
		}
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("catch-up reordered, duplicated or skipped messages: got %v, want %v", seen, want)
	}
	initialized, err := ManagedChatInbox(t.Context(), cfg, resource, peer, "", enrolledAt)
	if err != nil || initialized.Truncated || len(initialized.Messages) != chatHistoryPageLimit {
		t.Fatalf("unexpected initial managed catch-up page: %+v, %v", initialized, err)
	}
	for i, message := range initialized.Messages {
		if message.ID != want[firstEnrolled+i] {
			t.Fatalf("initial catch-up reordered or crossed enrollment at %d: got %s, want %s", i, message.ID, want[firstEnrolled+i])
		}
	}
	page, err := ChatInbox(t.Context(), cfg, resource, peer, "message-01", "", 0)
	if err != nil || !page.Truncated || len(page.Messages) > len(live.Messages) {
		t.Fatalf("foreign cursor should only show the retained live window with a gap: %+v, %v", page, err)
	}
}

func TestChatInboxPagesCorrelatedRepliesAcrossEvictions(t *testing.T) {
	cfg := Config{StateDir: t.TempDir()}
	const resource, peer, parent = "chat-test", "paired-peer", "original-request"
	path := chatPath(cfg, resource)
	var want []string
	appendNote := func(index int, owner, correlation string) {
		t.Helper()
		id := fmt.Sprintf("note-%03d", index)
		note := coordinatorNote{ID: id, MessageID: id, Peer: owner, Resource: resource,
			Text: id, ReplyTo: correlation}
		if _, err := appendMailboxNote(t.Context(), path, note, false, nil, true); err != nil {
			t.Fatal(err)
		}
		if owner == peer && correlation == parent {
			want = append(want, id)
		}
	}
	for i := range 112 {
		switch {
		case i%11 == 0:
			appendNote(i, "former-peer", parent)
		case i%2 == 0:
			appendNote(i, peer, "other-request")
		default:
			appendNote(i, peer, parent)
		}
	}
	live, err := readMailbox(path)
	if err != nil {
		t.Fatal(err)
	}
	// An interrupted eviction can leave the same item in both stores.
	if err := archiveChatNote(path, live.Messages[1], true); err != nil {
		t.Fatal(err)
	}
	first, err := ChatInbox(t.Context(), cfg, resource, peer, "", parent, 0)
	if err != nil || first.Truncated || len(first.Messages) != chatHistoryPageLimit {
		t.Fatalf("first correlation page = %+v, err = %v", first, err)
	}
	cursor := first.Messages[len(first.Messages)-1].ID
	appendNote(112, peer, parent)
	for i := 113; i < 150; i++ {
		appendNote(i, peer, "other-request")
	}
	appendNote(150, peer, parent)

	through := chatHistoryKey(live.Messages[len(live.Messages)-1])
	live.Messages = slices.DeleteFunc(live.Messages, func(note coordinatorNote) bool { return note.Peer != peer })
	stale, err := resumeChatInbox(t.Context(), path, peer, cursor, through, parent, live)
	if err != nil || len(stale.Messages) == 0 {
		t.Fatalf("could not resume the earlier snapshot: %+v, %v", stale, err)
	}
	for _, note := range stale.Messages {
		if key := chatHistoryKey(note); key > through {
			t.Fatalf("the earlier snapshot included a newly archived note: %+v", note)
		}
	}

	var seen []string
	for _, message := range first.Messages {
		seen = append(seen, message.ID)
	}
	for len(seen) < len(want) {
		page, err := ChatInbox(t.Context(), cfg, resource, peer, cursor, parent, 0)
		if err != nil || page.Truncated || len(page.Messages) == 0 || len(page.Messages) > chatHistoryPageLimit {
			t.Fatalf("correlation continuation = %+v, err = %v", page, err)
		}
		for _, message := range page.Messages {
			seen = append(seen, message.ID)
			cursor = message.ID
			if message.ReplyTo != parent {
				t.Fatalf("correlation page included another thread: %+v", message)
			}
		}
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("correlated replay skipped, duplicated, or reordered a reply: got %v, want %v", seen, want)
	}
	end, err := ChatInbox(t.Context(), cfg, resource, peer, cursor, parent, 0)
	if err != nil || end.Truncated || len(end.Messages) != 0 {
		t.Fatalf("expected end of correlated history: %+v, %v", end, err)
	}

	foreign, err := ChatInbox(t.Context(), cfg, resource, peer, "note-000", parent, 0)
	if err != nil || !foreign.Truncated || len(foreign.Messages) != 1 || foreign.Messages[0].ID != "note-150" {
		t.Fatalf("foreign cursor should only show the scoped live window with a gap: %+v, %v", foreign, err)
	}
}
