package actions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const ChatFileAction = "chat.file"
const chatFilePartSize = 32 << 10

// Managed replies supply complete verified text to a fresh, tool-free turn.
// Larger attachments still travel through the same mailbox.
const ManagedChatTextLimit = 64 << 10

var chatFileHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

type ChatAttachment struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type ChatFilePart struct {
	ChatAttachment
	MessageID   string `json:"messageId"`
	ReplyTo     string `json:"replyTo,omitempty"`
	ExpectReply bool   `json:"expectReply,omitempty"`
	Index       int64  `json:"index"`
	Data        []byte `json:"data"`
}

type chatFileManifest struct {
	ChatAttachment
	ReplyTo     string `json:"replyTo,omitempty"`
	ExpectReply bool   `json:"expectReply,omitempty"`
}

func (part ChatFilePart) last() int64 {
	if part.Size == 0 {
		return 0
	}
	return (part.Size - 1) / chatFilePartSize
}

func (part ChatFilePart) Valid() bool {
	if part.Size < 0 || part.Index < 0 || part.Index > part.last() ||
		(part.ExpectReply && part.ReplyTo != "") || !identifier.MatchString(part.MessageID) || (part.ReplyTo != "" && !identifier.MatchString(part.ReplyTo)) || !chatFileHash.MatchString(part.SHA256) ||
		len(part.Name) == 0 || len(part.Name) > 240 || part.Name == "." || part.Name == ".." ||
		strings.ContainsAny(part.Name, `/\`) || strings.ContainsFunc(part.Name, unicode.IsControl) {
		return false
	}
	expected := int64(chatFilePartSize)
	if part.Index == part.last() {
		expected = part.Size - part.Index*chatFilePartSize
	}
	return int64(len(part.Data)) == expected
}

func chatFileDir(cfg Config, resource, peer, message string) string {
	return filepath.Join(filepath.Dir(chatPath(cfg, resource)), "files", hash([]byte(peer+"\x00"+message)))
}

func chatFilePart(ctx context.Context, cfg Config, r Resource, req Request, _ string, recoverOnly bool) (json.RawMessage, error) {
	var part ChatFilePart
	if strict(req.Payload, &part) != nil || !part.Valid() {
		return nil, ErrInvalid
	}
	dir := chatFileDir(cfg, r.ID, req.Peer, part.MessageID)
	if err := privateDir(dir); err != nil {
		return nil, ErrUnavailable
	}
	lock, err := lockWorkspaceFile(filepath.Join(dir, ".lock"))
	if err != nil {
		return nil, ErrUnavailable
	}
	defer lock.Close()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	manifest := filepath.Join(dir, "manifest.json")
	var prior chatFileManifest
	intent := chatFileManifest{ChatAttachment: part.ChatAttachment, ReplyTo: part.ReplyTo, ExpectReply: part.ExpectReply}
	switch data, err := os.ReadFile(manifest); {
	case err == nil:
		if strict(data, &prior) != nil || prior != intent {
			return nil, ErrConflict
		}
	case errors.Is(err, os.ErrNotExist):
		if recoverOnly {
			return nil, ErrUncertain
		}
		if err = save(manifest, intent); err != nil {
			return nil, ErrUncertain
		}
	default:
		return nil, ErrUnavailable
	}
	published := filepath.Join(dir, "published.json")
	if _, err := os.Stat(published); err == nil {
		return chatFileReceipt(part, true)
	}
	chunk := filepath.Join(dir, chatFileChunk(part.Index))
	switch data, err := readChatChunk(chunk); {
	case err == nil:
		if !bytes.Equal(data, part.Data) {
			return nil, ErrConflict
		}
	case errors.Is(err, os.ErrNotExist):
		if recoverOnly {
			return nil, ErrUncertain
		}
		if err = save(chunk, part.Data); err != nil {
			return nil, ErrUncertain
		}
	default:
		return nil, ErrUnavailable
	}
	complete, err := assembleChatFile(ctx, dir, part)
	if err != nil {
		return nil, err
	}
	if complete {
		attachment := part.ChatAttachment
		note := coordinatorNote{ID: hash([]byte("file\x00" + req.Peer + "\x00" + part.MessageID)), Peer: req.Peer,
			Resource: r.ID, MessageID: part.MessageID, ReplyTo: part.ReplyTo, Attachment: &attachment}
		if _, err := appendMailboxNote(ctx, chatPath(cfg, r.ID), note, false, nil); err != nil {
			return nil, err
		}
		if err := save(published, true); err != nil {
			return nil, ErrUncertain
		}
		for index := int64(0); index <= part.last(); index++ {
			_ = os.Remove(filepath.Join(dir, chatFileChunk(index)))
		}
	}
	return chatFileReceipt(part, complete)
}

func chatFileReceipt(part ChatFilePart, published bool) (json.RawMessage, error) {
	result := map[string]any{"status": "completed", "messageId": part.MessageID}
	if published {
		result["attachment"] = part.ChatAttachment
	}
	return answer(result)
}

func chatFileChunk(index int64) string {
	return "part-" + strconv.FormatInt(index, 10) + ".json"
}

func readChatChunk(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var data []byte
	err = json.NewDecoder(io.LimitReader(f, 48<<10)).Decode(&data)
	return data, err
}

func assembleChatFile(ctx context.Context, dir string, part ChatFilePart) (bool, error) {
	if _, err := os.Stat(filepath.Join(dir, chatFileChunk(part.last()))); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, ErrUnavailable
	}
	complete, err := chatFileChunksPresent(ctx, dir, part.last())
	if err != nil || !complete {
		return false, err
	}
	out, err := os.CreateTemp(dir, ".assemble-*")
	if err != nil {
		return false, ErrUnavailable
	}
	defer os.Remove(out.Name())
	defer out.Close()
	digest := sha256.New()
	writer := io.MultiWriter(out, digest)
	var size int64
	for index := int64(0); index <= part.last(); index++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		data, err := readChatChunk(filepath.Join(dir, chatFileChunk(index)))
		if err != nil {
			return false, ErrUnavailable
		}
		n, err := writer.Write(data)
		if err != nil {
			return false, ErrUnavailable
		}
		size += int64(n)
	}
	if size != part.Size || hex.EncodeToString(digest.Sum(nil)) != part.SHA256 {
		return false, ErrInvalid
	}
	if out.Sync() != nil || out.Close() != nil || os.Rename(out.Name(), filepath.Join(dir, "body")) != nil {
		return false, ErrUncertain
	}
	return true, nil
}

// This checkpoint is a lower bound on the durable contiguous prefix. The
// transfer lock protects it, and every part is committed before it can advance.
// A lost checkpoint can be reconstructed from the part files.
func chatFileChunksPresent(ctx context.Context, dir string, last int64) (bool, error) {
	path := filepath.Join(dir, "contiguous.json")
	var from int64
	switch data, err := os.ReadFile(path); {
	case err == nil:
		if strict(data, &from) != nil || from < 0 || from > last {
			return false, ErrUnavailable
		}
	case !errors.Is(err, os.ErrNotExist):
		return false, ErrUnavailable
	}
	for index := from; index <= last; index++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		_, err := os.Stat(filepath.Join(dir, chatFileChunk(index)))
		if errors.Is(err, os.ErrNotExist) {
			if index != from {
				if err := save(path, index); err != nil {
					return false, ErrUncertain
				}
			}
			return false, nil
		}
		if err != nil {
			return false, ErrUnavailable
		}
	}
	return true, nil
}

// Keep reply intent in the attachment manifest so mailbox history can still
// be read by a helper that does not support answering attached questions.
func chatFileExpectsReply(cfg Config, resource, peer string, note coordinatorNote) bool {
	dir := chatFileDir(cfg, resource, peer, note.MessageID)
	body, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return false
	}
	var manifest chatFileManifest
	return strict(body, &manifest) == nil && manifest.ExpectReply && manifest.ReplyTo == "" && manifest.ChatAttachment == *note.Attachment
}

// ManagedChatAttachmentText reads only the already published body of a
// request from the enrolled peer. Verify it again before invoking a model.
func ManagedChatAttachmentText(cfg Config, resource, peer string, note ChatNote) (string, error) {
	attachment := note.Attachment
	if !note.ExpectReply || note.ReplyTo != "" || attachment == nil ||
		attachment.Size < 1 || attachment.Size > ManagedChatTextLimit {
		return "", ErrInvalid
	}
	f, err := os.Open(filepath.Join(chatFileDir(cfg, resource, peer, note.MessageID), "body"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, attachment.Size+1))
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(body)
	if int64(len(body)) != attachment.Size || hex.EncodeToString(digest[:]) != attachment.SHA256 ||
		!utf8.Valid(body) || bytes.ContainsRune(body, '\x00') || strings.TrimSpace(string(body)) == "" {
		return "", ErrInvalid
	}
	return string(body), nil
}

func ReadChatFile(ctx context.Context, cfg Config, resource, peer, id string, offset int64) (any, error) {
	inbox, err := readChatInbox(ctx, cfg, resource, peer, "", "", 0, false)
	if err != nil {
		return nil, err
	}
	for _, note := range inbox.Messages {
		if note.ID != id || note.Attachment == nil {
			continue
		}
		if offset < 0 || offset > note.Attachment.Size {
			return nil, ErrInvalid
		}
		f, err := os.Open(filepath.Join(chatFileDir(cfg, resource, peer, note.MessageID), "body"))
		if err != nil {
			return nil, ErrUnavailable
		}
		defer f.Close()
		data := make([]byte, min(int64(chatFilePartSize), note.Attachment.Size-offset))
		if _, err := f.ReadAt(data, offset); err != nil {
			return nil, ErrUnavailable
		}
		return map[string]any{"data": data, "offset": offset, "nextOffset": offset + int64(len(data)), "size": note.Attachment.Size, "sha256": note.Attachment.SHA256}, nil
	}
	return nil, ErrDenied
}
