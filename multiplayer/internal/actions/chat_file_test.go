package actions

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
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
