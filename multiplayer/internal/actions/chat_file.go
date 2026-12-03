package actions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const ChatFileAction = "chat.file"
const ChatFileQuestionCapability = "ac-chat.file-questions"
const ChatPagedMessageCapability = "ac-chat.paged-messages"
const ChatTextAttachmentName = "message.txt"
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
	MessageID   string     `json:"messageId"`
	ReplyTo     string     `json:"replyTo,omitempty"`
	ExpectReply bool       `json:"expectReply,omitempty"`
	Question    string     `json:"question,omitempty"`
	Topic       *ChatTopic `json:"topic,omitempty"`
	Index       int64      `json:"index"`
	Data        []byte     `json:"data"`
}

type chatFileManifest struct {
	ChatAttachment
	ReplyTo     string `json:"replyTo,omitempty"`
	ExpectReply bool   `json:"expectReply,omitempty"`
	Question    string `json:"question,omitempty"`
}

func (part ChatFilePart) last() int64 {
	if part.Size == 0 {
		return 0
	}
	return (part.Size - 1) / chatFilePartSize
}

func (part ChatFilePart) Valid() bool {
	if (part.Question != "" && (!part.ExpectReply || !ChatInlineTextFits(part.Question) || !utf8.ValidString(part.Question) ||
		strings.ContainsRune(part.Question, '\x00'))) || !part.Topic.valid() || part.Size < 0 || part.Index < 0 || part.Index > part.last() ||
		!identifier.MatchString(part.MessageID) || (part.ReplyTo != "" && !identifier.MatchString(part.ReplyTo)) || !chatFileHash.MatchString(part.SHA256) ||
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
	topicPath := filepath.Join(dir, "topic.json")
	storedTopic, err := loadChatTopic(topicPath)
	if err != nil {
		return nil, err
	}
	manifest := filepath.Join(dir, "manifest.json")
	var prior chatFileManifest
	intent := chatFileManifest{ChatAttachment: part.ChatAttachment, ReplyTo: part.ReplyTo, ExpectReply: part.ExpectReply, Question: part.Question}
	switch data, err := os.ReadFile(manifest); {
	case err == nil:
		if strict(data, &prior) != nil || prior != intent || !SameChatTopic(storedTopic, part.Topic) {
			return nil, ErrConflict
		}
	case errors.Is(err, os.ErrNotExist):
		if recoverOnly {
			return nil, ErrUncertain
		}
		if storedTopic != nil && !SameChatTopic(storedTopic, part.Topic) {
			return nil, ErrConflict
		}
		if part.Topic != nil && storedTopic == nil {
			if err := storeChatTopic(topicPath, part.Topic); err != nil {
				return nil, err
			}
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
	next, err := loadChatFileProgress(dir, part.last())
	if err != nil {
		return nil, err
	}
	if err := stageChatFilePart(dir, part, next, recoverOnly); err != nil {
		return nil, err
	}
	complete, err := assembleChatFile(ctx, dir, part, next)
	if err != nil {
		return nil, err
	}
	if complete {
		attachment := part.ChatAttachment
		note := coordinatorNote{ID: hash([]byte("file\x00" + req.Peer + "\x00" + part.MessageID)), Peer: req.Peer,
			Resource: r.ID, MessageID: part.MessageID, ReplyTo: part.ReplyTo, Attachment: &attachment}
		path := chatPath(cfg, r.ID)
		preserveTopic := func() error { return storeChatTopic(chatTopicPath(path, note.ID), part.Topic) }
		if _, err := appendMailboxNote(ctx, path, note, false, preserveTopic, true); err != nil {
			return nil, err
		}
		if err := save(published, true); err != nil {
			return nil, ErrUncertain
		}
		_ = os.Remove(filepath.Join(dir, chatFileVerificationPath))
	}
	return chatFileReceipt(part, complete)
}

func chatFileReceipt(part ChatFilePart, published bool) (json.RawMessage, error) {
	result := map[string]any{"status": "completed", "messageId": part.MessageID}
	if published {
		result["attachment"] = part.ChatAttachment
		if part.Question != "" {
			result["questionSha256"] = hash([]byte(part.Question))
		}
		if part.Topic != nil {
			result["topic"] = part.Topic
		}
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

const chatFileProgress = "assembled-parts.json"

func loadChatFileProgress(dir string, last int64) (int64, error) {
	raw, err := os.ReadFile(filepath.Join(dir, chatFileProgress))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	var next int64
	if err != nil || strict(raw, &next) != nil || next < 1 || next > last+1 {
		return 0, ErrUnavailable
	}
	return next, nil
}

func stageChatFilePart(dir string, part ChatFilePart, next int64, recoverOnly bool) error {
	chunk := filepath.Join(dir, chatFileChunk(part.Index))
	if part.Index < next {
		body, err := os.Open(filepath.Join(dir, "body"))
		if err != nil {
			return ErrUnavailable
		}
		defer body.Close()
		data := make([]byte, len(part.Data))
		if _, err := body.ReadAt(data, part.Index*chatFilePartSize); err != nil {
			return ErrUnavailable
		}
		if !bytes.Equal(data, part.Data) {
			return ErrConflict
		}
		_ = os.Remove(chunk) // A crash can leave a shard past its committed checkpoint.
		return nil
	}
	switch data, err := readChatChunk(chunk); {
	case err == nil:
		if !bytes.Equal(data, part.Data) {
			return ErrConflict
		}
	case errors.Is(err, os.ErrNotExist):
		if recoverOnly || save(chunk, part.Data) != nil {
			return ErrUncertain
		}
	default:
		return ErrUnavailable
	}
	return nil
}

// The file remains private until the inbox note is committed. It may have
// writes after the checkpoint from a failed batch. The shards are retained
// until the checkpoint advances, so replay overwrites that tail safely.
func assembleChatFile(ctx context.Context, dir string, part ChatFilePart, next int64) (bool, error) {
	last := part.last()
	if next <= last {
		if _, err := os.Stat(filepath.Join(dir, chatFileChunk(next))); errors.Is(err, os.ErrNotExist) {
			return false, nil
		} else if err != nil {
			return false, ErrUnavailable
		}
	}
	body, err := os.OpenFile(filepath.Join(dir, "body"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return false, ErrUnavailable
	}
	defer body.Close()
	info, err := body.Stat()
	offset := part.Size
	if next <= last {
		offset = next * chatFilePartSize
	}
	if err != nil || info.Size() < offset {
		return false, ErrUnavailable
	}
	for next <= last {
		from := next
		const batchParts = 128
		for next <= last && next-from < batchParts {
			if err := ctx.Err(); err != nil {
				return false, ErrUncertain
			}
			data, err := readChatChunk(filepath.Join(dir, chatFileChunk(next)))
			if errors.Is(err, os.ErrNotExist) {
				break
			}
			expected := int64(chatFilePartSize)
			if next == last {
				expected = part.Size - next*chatFilePartSize
			}
			if err != nil || int64(len(data)) != expected {
				return false, ErrUnavailable
			}
			if _, err := body.WriteAt(data, next*chatFilePartSize); err != nil {
				return false, ErrUnavailable
			}
			next++
		}
		if from == next {
			return false, nil
		}
		if body.Sync() != nil || save(filepath.Join(dir, chatFileProgress), next) != nil {
			return false, ErrUncertain
		}
		for index := from; index < next; index++ {
			_ = os.Remove(filepath.Join(dir, chatFileChunk(index)))
		}
		if next <= last && next-from < batchParts {
			return false, nil
		}
	}
	return verifyChatFile(ctx, body, part.ChatAttachment)
}

const chatFileVerificationPath = "verified-prefix.json"

type chatFileStamp struct {
	Device   uint64
	Inode    uint64
	Size     int64
	Modified time.Time
}

func chatFileBodyStamp(body *os.File, size int64) (chatFileStamp, error) {
	info, err := body.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return chatFileStamp{}, ErrUnavailable
	}
	stat := info.Sys().(*syscall.Stat_t)
	return chatFileStamp{Device: uint64(stat.Dev), Inode: uint64(stat.Ino), Size: size, Modified: info.ModTime().UTC()}, nil
}

type chatFileVerification struct {
	Body        chatFileStamp
	Expected    string
	Offset      int64
	DigestState []byte
}

func verifyChatFile(ctx context.Context, body *os.File, attachment ChatAttachment) (bool, error) {
	stamp, err := chatFileBodyStamp(body, attachment.Size)
	if err != nil {
		return false, err
	}
	path := filepath.Join(filepath.Dir(body.Name()), chatFileVerificationPath)
	digest := sha256.New()
	var saved chatFileVerification
	var offset int64
	if raw, err := os.ReadFile(path); err == nil && strict(raw, &saved) == nil &&
		saved.Body == stamp && saved.Expected == attachment.SHA256 && saved.Offset > 0 && saved.Offset <= attachment.Size {
		if digest.(encoding.BinaryUnmarshaler).UnmarshalBinary(saved.DigestState) == nil {
			offset = saved.Offset
		} else {
			digest.Reset()
		}
	}
	savePrefix := func() error {
		current, err := chatFileBodyStamp(body, attachment.Size)
		if err != nil || current != stamp {
			_ = os.Remove(path)
			return ErrUnavailable
		}
		state, err := digest.(encoding.BinaryMarshaler).MarshalBinary()
		if err != nil {
			return ErrUnavailable
		}
		return save(path, chatFileVerification{Body: stamp, Expected: attachment.SHA256, Offset: offset, DigestState: state})
	}
	const checkpointBytes = 32 << 20
	lastCheckpoint := offset
	buf := make([]byte, 256<<10)
	for offset < attachment.Size {
		if ctx.Err() != nil {
			if offset > lastCheckpoint {
				_ = savePrefix() // Earlier durable work remains usable if this save fails.
			}
			return false, ErrUncertain
		}
		want := int(min(int64(len(buf)), attachment.Size-offset))
		n, err := body.ReadAt(buf[:want], offset)
		if err != nil || n != want {
			return false, ErrUnavailable
		}
		digest.Write(buf[:n])
		offset += int64(n)
		if offset-lastCheckpoint >= checkpointBytes && offset < attachment.Size {
			if savePrefix() != nil {
				return false, ErrUncertain
			}
			lastCheckpoint = offset
		}
	}
	current, err := chatFileBodyStamp(body, attachment.Size)
	if err != nil || current != stamp {
		_ = os.Remove(path)
		return false, ErrUnavailable
	}
	if hex.EncodeToString(digest.Sum(nil)) != attachment.SHA256 {
		_ = os.Remove(path)
		return false, ErrInvalid
	}
	if ctx.Err() != nil {
		if offset > lastCheckpoint {
			_ = savePrefix()
		}
		return false, ErrUncertain
	}
	return true, nil
}

// Keep reply intent in the attachment manifest so mailbox history can still
// be read by a helper that does not support answering attached questions.
func chatFileExpectsReply(cfg Config, resource, peer string, note coordinatorNote) bool {
	requested, _ := chatFileReplyRequest(cfg, resource, peer, note)
	return requested
}

func chatFileReplyRequest(cfg Config, resource, peer string, note coordinatorNote) (bool, string) {
	dir := chatFileDir(cfg, resource, peer, note.MessageID)
	body, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return false, ""
	}
	var manifest chatFileManifest
	if strict(body, &manifest) != nil || !manifest.ExpectReply || manifest.ReplyTo != note.ReplyTo || manifest.ChatAttachment != *note.Attachment {
		return false, ""
	}
	return true, manifest.Question
}

// ManagedChatAttachmentText reads only the already published body of a
// request from the enrolled peer. Verify it again before invoking a model.
func ManagedChatAttachmentText(cfg Config, resource, peer string, note ChatNote) (string, error) {
	attachment := note.Attachment
	if !note.ExpectReply || attachment == nil ||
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
	note, err := FindChatNote(ctx, cfg, resource, peer, id)
	if err != nil {
		return nil, err
	}
	if note.Attachment == nil {
		return nil, ErrDenied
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
