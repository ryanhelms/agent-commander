package device

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/identity"
)

const chatSentTimestamp = "20060102T150405.000000000Z"

type chatSentContent struct {
	Question     string                  `json:"question,omitempty"`
	MessageID    string                  `json:"messageId"`
	ReplyTo      string                  `json:"replyTo,omitempty"`
	Text         string                  `json:"text,omitempty"`
	Attachment   *actions.ChatAttachment `json:"attachment,omitempty"`
	DeliveryOnly bool                    `json:"deliveryOnly,omitempty"`
	ExpectReply  bool                    `json:"expectReply,omitempty"`
	Topic        *actions.ChatTopic      `json:"topic,omitempty"`
}

// chatUpload stores the local inputs that reproduce a file's logical ID.
// The source path is deliberately absent.
type chatUpload struct {
	ID      string `json:"id"`
	ReplyTo string `json:"replyTo,omitempty"`
	ReplyID string `json:"replyId,omitempty"`
	Topic   string `json:"topic,omitempty"`
}

type chatSentRecord struct {
	chatSentContent
	AttemptedAt time.Time   `json:"attemptedAt"`
	Upload      *chatUpload `json:"upload,omitempty"`
}

type chatSentLocal struct {
	upload       *chatUpload
	managedReply []byte
}

type chatSentIntent struct {
	peer    string
	content chatSentContent
	chatSentLocal
}

func sentChatIntent(peer, action string, payload json.RawMessage) (chatSentIntent, error) {
	var payloadFields struct {
		chatSentContent
		actions.ChatAttachment
	}
	if err := json.Unmarshal(payload, &payloadFields); err != nil || !chatMessageID(payloadFields.MessageID) {
		return chatSentIntent{}, actions.ErrInvalid
	}
	content := payloadFields.chatSentContent
	if action == actions.ChatFileAction {
		if payloadFields.Name == "" {
			return chatSentIntent{}, actions.ErrInvalid
		}
		content.Attachment = &payloadFields.ChatAttachment
	}
	return chatSentIntent{peer: peer, content: content}, nil
}

func chatMessageID(id string) bool {
	bytes, err := hex.DecodeString(id)
	return err == nil && len(bytes) == 32 && hex.EncodeToString(bytes) == id
}

func (a *Agent) chatSentDir(s identity.Session, peer string) string {
	return filepath.Join(a.cfg.Dir, key(s.User), "chat-outbox", key(s.Device+"\x00"+peer))
}

func readChatSent(path string) (chatSentRecord, error) {
	var record chatSentRecord
	raw, err := os.ReadFile(path)
	if err != nil {
		return record, err
	}
	if json.Unmarshal(raw, &record) != nil || !chatMessageID(record.MessageID) || record.AttemptedAt.IsZero() {
		return record, actions.ErrUnavailable
	}
	return record, nil
}

func chatSentKey(record chatSentRecord) string {
	return record.AttemptedAt.UTC().Format(chatSentTimestamp) + "-" + record.MessageID
}

func matchesManagedFileReply(attachment *actions.ChatAttachment, reply []byte) bool {
	if attachment == nil || len(reply) == 0 || len(reply) > actions.ManagedChatTextLimit ||
		attachment.Size != int64(len(reply)) || !utf8.Valid(reply) {
		return false
	}
	digest := sha256.Sum256(reply)
	return attachment.SHA256 == hex.EncodeToString(digest[:])
}

func (a *Agent) priorChatText(s identity.Session, peer, messageID string) string {
	if !chatMessageID(messageID) {
		return ""
	}
	path := filepath.Join(a.chatSentDir(s, peer), "items", messageID)
	record, err := readChatSent(path + ".json")
	if err != nil || record.MessageID != messageID {
		return ""
	}
	if record.Attachment == nil {
		return record.Text
	}
	body, err := os.Open(path + ".reply.txt")
	if err != nil {
		return ""
	}
	defer body.Close()
	reply, err := io.ReadAll(io.LimitReader(body, actions.ManagedChatTextLimit+1))
	if err != nil || !matchesManagedFileReply(record.Attachment, reply) {
		return ""
	}
	return string(reply)
}

func (a *Agent) storeChatSent(ctx context.Context, s identity.Session, intent chatSentIntent) error {
	dir := a.chatSentDir(s, intent.peer)
	items, index := filepath.Join(dir, "items"), filepath.Join(dir, "index")
	base := filepath.Join(items, intent.content.MessageID)
	path := base + ".json"
	unlock, err := a.lockSubmission(ctx, path)
	if err != nil {
		return err
	}
	defer unlock()
	record, err := readChatSent(path)
	switch {
	case err == nil:
		if !reflect.DeepEqual(record.chatSentContent, intent.content) {
			return actions.ErrConflict
		}
		// A retry from an older journal can fill in the missing local
		// resume inputs without changing the wire intent or its first time.
		if record.Upload == nil && intent.upload != nil {
			record.Upload = intent.upload
			if err := save(path, record); err != nil {
				return err
			}
		}
	case errors.Is(err, os.ErrNotExist):
		for _, dir := range []string{items, index} {
			if err := privateDir(dir); err != nil {
				return err
			}
		}
		record = chatSentRecord{chatSentContent: intent.content, AttemptedAt: time.Now().UTC(), Upload: intent.upload}
		if err := save(path, record); err != nil {
			return err
		}
	default:
		return err
	}
	// Retain generated file replies locally before posting them. The indexed
	// sent record remains compatible with older helpers and exposes metadata.
	if len(intent.managedReply) > 0 {
		if !matchesManagedFileReply(record.Attachment, intent.managedReply) {
			return actions.ErrInvalid
		}
		if err := writePrivateFile(base+".reply.txt", func(w io.Writer) error {
			_, err := w.Write(intent.managedReply)
			return err
		}); err != nil {
			return err
		}
	}
	// A restart between the two writes can leave a record without its
	// marker. Finish the index before this submission can reach the relay.
	marker := filepath.Join(index, chatSentKey(record)+".json")
	if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
		return save(marker, true)
	} else {
		return err
	}
}

func (a *Agent) chatSentHistory(ctx context.Context, s identity.Session, binding chatBinding, before string, limit int) (any, error) {
	result, err := a.readChatSentHistory(ctx, s, binding.peer, binding.peerHandle, before, limit)
	if err != nil {
		return nil, err
	}
	if _, err := a.activeChat(s, binding.token); err != nil {
		return nil, err
	}
	return result, nil
}

func (a *Agent) readChatSentHistory(ctx context.Context, s identity.Session, peer, handle, before string, limit int) (any, error) {
	if limit < 1 || limit > 32 || (before != "" && !chatMessageID(before)) {
		return nil, actions.ErrInvalid
	}
	dir := a.chatSentDir(s, peer)
	items := filepath.Join(dir, "items")
	cutoff := ""
	if before != "" {
		cursor, err := readChatSent(filepath.Join(items, before+".json"))
		if errors.Is(err, os.ErrNotExist) {
			return nil, actions.ErrDenied
		}
		if err != nil {
			return nil, err
		}
		if cursor.MessageID != before {
			return nil, actions.ErrUnavailable
		}
		cutoff = chatSentKey(cursor)
	}
	index, err := os.ReadDir(filepath.Join(dir, "index"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	result := struct {
		To         string           `json:"to"`
		Messages   []chatSentRecord `json:"messages"`
		NextBefore string           `json:"nextBefore,omitempty"`
	}{To: handle, Messages: make([]chatSentRecord, 0, limit)}
	for i := len(index) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name, ok := strings.CutSuffix(index[i].Name(), ".json")
		const idOffset = len(chatSentTimestamp) + 1
		if !ok || len(name) != idOffset+64 || (cutoff != "" && name >= cutoff) {
			continue
		}
		id := name[idOffset:]
		if !chatMessageID(id) {
			continue
		}
		if len(result.Messages) == limit {
			result.NextBefore = result.Messages[limit-1].MessageID
			break
		}
		record, err := readChatSent(filepath.Join(items, id+".json"))
		if err != nil {
			return nil, err
		}
		if record.MessageID != id || chatSentKey(record) != name {
			return nil, actions.ErrUnavailable
		}
		result.Messages = append(result.Messages, record)
	}
	return result, nil
}
