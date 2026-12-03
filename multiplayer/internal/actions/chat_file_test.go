package actions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestChatFileResumesAssemblyFromCommittedPrefix(t *testing.T) {
	cfg := Config{StateDir: t.TempDir()}
	resource := Resource{ID: "chat-test"}
	const peer = "paired-peer"
	const message = "multipart-message"
	const lastIndex = 130
	first := bytes.Repeat([]byte{'A'}, chatFilePartSize)
	second := bytes.Repeat([]byte{'B'}, chatFilePartSize)
	last := []byte("final part")
	expected := append(append(bytes.Clone(first), bytes.Repeat(second, lastIndex-1)...), last...)
	digest := sha256.Sum256(expected)
	attachment := ChatAttachment{
		Name: "sample.bin", Size: int64(len(expected)), SHA256: hex.EncodeToString(digest[:]),
	}
	deliver := func(index int64, data []byte, recoverOnly bool) (json.RawMessage, error) {
		t.Helper()
		raw, err := json.Marshal(ChatFilePart{ChatAttachment: attachment, MessageID: message, Index: index, Data: data})
		if err != nil {
			t.Fatal(err)
		}
		return chatFilePart(t.Context(), cfg, resource, Request{Peer: peer, Payload: raw}, "", recoverOnly)
	}

	// Simulate a legacy out-of-order backlog large enough to cross a
	// checkpoint batch when the missing first part arrives.
	dir := chatFileDir(cfg, resource.ID, peer, message)
	if err := privateDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := save(filepath.Join(dir, "manifest.json"), chatFileManifest{ChatAttachment: attachment}); err != nil {
		t.Fatal(err)
	}
	if err := save(filepath.Join(dir, "contiguous.json"), 0); err != nil {
		t.Fatal(err)
	}
	for index := int64(1); index < lastIndex; index++ {
		if err := save(filepath.Join(dir, chatFileChunk(index)), second); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := deliver(0, first, false); err != nil {
		t.Fatal(err)
	}
	progress, err := loadChatFileProgress(dir, lastIndex)
	if err != nil || progress != lastIndex {
		t.Fatalf("committed prefix = %d, err = %v", progress, err)
	}
	for index := int64(0); index < progress; index++ {
		if _, err := os.Stat(filepath.Join(dir, chatFileChunk(index))); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("committed shard %d still has a separate copy: %v", index, err)
		}
	}
	before, err := ChatInbox(t.Context(), cfg, resource.ID, peer, "", "", 0)
	if err != nil || len(before.Messages) != 0 {
		t.Fatalf("incomplete file was offered to the inbox: %+v, %v", before, err)
	}
	if _, err := deliver(0, first, true); err != nil {
		t.Fatalf("retry could not find committed bytes: %v", err)
	}
	if _, err := deliver(0, second, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("retry accepted different committed bytes: %v", err)
	}
	if _, err := deliver(lastIndex, last, true); !errors.Is(err, ErrUncertain) {
		t.Fatalf("recovery staged a new part: %v", err)
	}

	// Simulate interruption between updating the body and its checkpoint.
	bodyPath := filepath.Join(dir, "body")
	body, err := os.OpenFile(bodyPath, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = body.Write(bytes.Repeat([]byte{'?'}, len(last)))
	if closeErr := body.Close(); err != nil || closeErr != nil {
		t.Fatalf("write interrupted tail: %v / %v", err, closeErr)
	}
	result, err := deliver(lastIndex, last, false)
	var published struct{ Attachment *ChatAttachment }
	if err != nil || json.Unmarshal(result, &published) != nil || published.Attachment == nil || *published.Attachment != attachment {
		t.Fatalf("missing publication proof: %s, %v", result, err)
	}
	assembled, err := os.ReadFile(bodyPath)
	if err != nil || !bytes.Equal(assembled, expected) {
		t.Fatalf("assembled body differs after restart: %v", err)
	}
	if _, err := deliver(lastIndex, last, true); err != nil {
		t.Fatalf("final part could not be replayed: %v", err)
	}
	inbox, err := ChatInbox(t.Context(), cfg, resource.ID, peer, "", "", 0)
	if err != nil || len(inbox.Messages) != 1 || inbox.Messages[0].Attachment == nil {
		t.Fatalf("replay did not leave exactly one attachment: %+v, %v", inbox, err)
	}
}

func TestChatFileRejectsCorruptAssembledBytes(t *testing.T) {
	dir := t.TempDir()
	body, err := os.Create(filepath.Join(dir, "body"))
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if _, err := body.WriteAt([]byte("bad"), 0); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("yes"))
	verified, err := verifyChatFile(t.Context(), body, ChatAttachment{
		Size: 3, SHA256: hex.EncodeToString(digest[:]),
	})
	if verified || !errors.Is(err, ErrInvalid) {
		t.Fatalf("verified a different body: %t, %v", verified, err)
	}
}

// A deterministic cancellation boundary avoids relying on disk timing.
type chatVerifyReadBudget struct {
	context.Context
	cancel context.CancelFunc
	checks int
}

func (ctx *chatVerifyReadBudget) Err() error {
	if ctx.checks == 0 {
		ctx.cancel()
	} else {
		ctx.checks--
	}
	return ctx.Context.Err()
}

func TestChatFileVerificationResumesAfterCancellation(t *testing.T) {
	for _, changed := range []bool{false, true} {
		name := "resume"
		if changed {
			name = "changed-body"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "body")
			const readSize = 256 << 10
			contents := append(bytes.Repeat([]byte{0xaa}, 2*readSize), 0x55)
			if err := os.WriteFile(path, contents, 0600); err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(contents)
			attachment := ChatAttachment{Size: int64(len(contents)), SHA256: hex.EncodeToString(digest[:])}

			check := func(checks int) (bool, error) {
				t.Helper()
				body, err := os.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer body.Close()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				return verifyChatFile(&chatVerifyReadBudget{Context: ctx, cancel: cancel, checks: checks}, body, attachment)
			}
			if ok, err := check(2); ok || !errors.Is(err, ErrUncertain) {
				t.Fatalf("interrupted verification returned %v, %v", ok, err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, chatFileVerificationPath))
			var saved chatFileVerification
			if err != nil || strict(raw, &saved) != nil || saved.Offset != 2*readSize {
				t.Fatalf("verification did not retain its prefix: %+v, %v", saved, err)
			}

			if changed {
				contents[0] ^= 0xff
				if err := os.WriteFile(path, contents, 0600); err != nil {
					t.Fatal(err)
				}
				modified := saved.Body.Modified.Add(time.Second)
				if err := os.Chtimes(path, modified, modified); err != nil {
					t.Fatal(err)
				}
				if ok, err := check(4); ok || !errors.Is(err, ErrInvalid) {
					t.Fatalf("the checkpoint hid changed bytes: %v, %v", ok, err)
				}
				return
			}
			// Only one read and the final cancellation check fit. Rehashing
			// the prefix would run out of budget again.
			if ok, err := check(2); !ok || err != nil {
				t.Fatalf("the reopened file did not resume verification: %v, %v", ok, err)
			}
		})
	}
}

func TestChatFileExportRestoresCommittedCopyAndVerification(t *testing.T) {
	cfg := Config{StateDir: t.TempDir()}
	resource := Resource{ID: "chat-test"}
	const peer = "paired-peer"
	contents := bytes.Repeat([]byte{'w'}, chatFilePartSize+7)
	digest := sha256.Sum256(contents)
	attachment := ChatAttachment{Name: "resumed.bin", Size: int64(len(contents)), SHA256: hex.EncodeToString(digest[:])}
	for index, data := range [][]byte{contents[:chatFilePartSize], contents[chatFilePartSize:]} {
		raw, err := json.Marshal(ChatFilePart{ChatAttachment: attachment, MessageID: "export-test", Index: int64(index), Data: data})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := chatFilePart(t.Context(), cfg, resource, Request{Peer: peer, Payload: raw}, "", false); err != nil {
			t.Fatal(err)
		}
	}
	inbox, err := ChatInbox(t.Context(), cfg, resource.ID, peer, "", "", 0)
	if err != nil || len(inbox.Messages) != 1 {
		t.Fatalf("received attachment: %+v, %v", inbox, err)
	}
	target := filepath.Join(t.TempDir(), "downloaded.bin")
	id := inbox.Messages[0].ID
	export := func() (ChatFileExport, error) {
		return ExportChatFile(t.Context(), cfg, resource.ID, peer, id, target, attachment.SHA256, chatFilePartSize)
	}
	first, err := export()
	if err != nil || first.NextOffset != chatFilePartSize || first.Complete || first.VerifiedBytes != 0 {
		t.Fatalf("first export: %+v, %v", first, err)
	}
	files, err := filepath.Glob(filepath.Join(filepath.Dir(target), ".ac-chat-export-*", "attachment"))
	if err != nil || len(files) != 1 {
		t.Fatalf("staged attachment: %v, %v", files, err)
	}
	body, err := os.OpenFile(files[0], os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := body.WriteString("interrupted tail")
	if closeErr := body.Close(); writeErr != nil || closeErr != nil {
		t.Fatalf("stage interrupted tail: %v / %v", writeErr, closeErr)
	}
	second, err := export()
	if err != nil || second.NextOffset != attachment.Size || second.Complete || second.VerifiedBytes != chatFilePartSize-7 {
		t.Fatalf("copy did not resume or verification did not pause: %+v, %v", second, err)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unverified target was visible: %v", err)
	}
	last, err := export()
	output, readErr := os.ReadFile(target)
	if err != nil || readErr != nil || !last.Complete || !last.Verified || !bytes.Equal(output, contents) {
		t.Fatalf("published resumed file: %+v, %v / %v", last, err, readErr)
	}
	if _, err := export(); err == nil {
		t.Fatal("export replaced an existing path")
	}
}

func TestChatFileQuestionBindsAllPartsAndReceivesProof(t *testing.T) {
	cfg := Config{StateDir: t.TempDir()}
	resource := Resource{ID: "chat-test"}
	const peer = "file-sender"
	const question = "Which dock is listed?"
	text := make([]byte, chatFilePartSize+1)
	for i := range text {
		text[i] = 'x'
	}
	digest := sha256.Sum256(text)
	part := ChatFilePart{
		ChatAttachment: ChatAttachment{Name: "document.txt", Size: int64(len(text)), SHA256: hex.EncodeToString(digest[:])},
		MessageID:      "file-question", Question: question, ExpectReply: true, Data: text[:chatFilePartSize],
	}
	receive := func(part ChatFilePart) (json.RawMessage, error) {
		t.Helper()
		raw, err := json.Marshal(part)
		if err != nil {
			t.Fatal(err)
		}
		return chatFilePart(t.Context(), cfg, resource, Request{Peer: peer, Payload: raw}, "", false)
	}
	if _, err := receive(part); err != nil {
		t.Fatal(err)
	}
	part.Index, part.Data = 1, text[chatFilePartSize:]
	changed := part
	changed.Question = "Which shipment is listed?"
	if _, err := receive(changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("a different question reused the same attachment: %v", err)
	}
	withoutReply := part
	withoutReply.ExpectReply = false
	if _, err := receive(withoutReply); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a question was accepted without reply intent: %v", err)
	}
	raw, err := receive(part)
	if err != nil {
		t.Fatal(err)
	}
	var proof struct {
		QuestionSHA256 string
		Attachment     ChatAttachment
	}
	if err := json.Unmarshal(raw, &proof); err != nil || proof.QuestionSHA256 != hash([]byte(question)) || proof.Attachment != part.ChatAttachment {
		t.Fatalf("publication did not attest the original question and file: %+v %v", proof, err)
	}
	inbox, err := ManagedChatInbox(t.Context(), cfg, resource.ID, peer, "", time.Time{})
	if err != nil || len(inbox.Messages) != 1 || inbox.Messages[0].Question != question || !inbox.Messages[0].ExpectReply {
		t.Fatalf("published document did not carry its separate question: %+v %v", inbox, err)
	}
}
