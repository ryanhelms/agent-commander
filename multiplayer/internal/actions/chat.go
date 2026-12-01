package actions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const ChatAction = "chat.message"
const ChatTopicsCapability = "ac-chat.topics"

type ChatTopic struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// NewChatTopic gives the same name the same identity in either direction
// between these relay accounts. The inbox also scopes it by account and relay.
func NewChatTopic(owner, peer, name string) (*ChatTopic, error) {
	name = strings.Join(strings.Fields(name), " ")
	if owner > peer {
		owner, peer = peer, owner
	}
	topic := &ChatTopic{ID: hash([]byte("chat-topic\x00" + owner + "\x00" + peer + "\x00" + strings.ToLower(name))), Name: name}
	if !topic.valid() {
		return nil, ErrInvalid
	}
	return topic, nil
}

func (t *ChatTopic) valid() bool {
	return t == nil || (chatFileHash.MatchString(t.ID) && len(t.Name) > 0 && len(t.Name) <= 120 &&
		utf8.ValidString(t.Name) && strings.Join(strings.Fields(t.Name), " ") == t.Name &&
		!strings.ContainsFunc(t.Name, unicode.IsControl))
}

func SameChatTopic(a, b *ChatTopic) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func chatTopicPath(path, id string) string {
	return filepath.Join(filepath.Dir(path), "topics", id+".json")
}

func loadChatTopic(path string) (*ChatTopic, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	var topic *ChatTopic
	if err != nil || strict(raw, &topic) != nil || topic == nil || !topic.valid() {
		return nil, ErrUnavailable
	}
	return topic, nil
}

func storeChatTopic(path string, topic *ChatTopic) error {
	if topic == nil {
		return nil
	}
	if err := privateDir(filepath.Dir(path)); err != nil {
		return ErrUnavailable
	}
	return save(path, topic)
}

type ChatPayload struct {
	Text         string     `json:"text"`
	MessageID    string     `json:"messageId"`
	ReplyTo      string     `json:"replyTo,omitempty"`
	DeliveryOnly bool       `json:"deliveryOnly,omitempty"`
	ExpectReply  bool       `json:"expectReply,omitempty"`
	Topic        *ChatTopic `json:"topic,omitempty"`
}

func (p ChatPayload) Valid() bool {
	return ChatInlineTextFits(p.Text) && identifier.MatchString(p.MessageID) &&
		(p.ReplyTo == "" || identifier.MatchString(p.ReplyTo)) &&
		(!p.ExpectReply || (p.ReplyTo != "" && !p.DeliveryOnly)) && p.Topic.valid()
}

func ChatInlineTextFits(text string) bool {
	encoded, _ := json.Marshal(text)
	return strings.TrimSpace(text) != "" && len(encoded) <= 4096
}

func chatPath(cfg Config, resource string) string {
	return filepath.Join(cfg.StateDir, "chat", hash([]byte(resource)), "messages.json")
}

func chatMessage(ctx context.Context, cfg Config, r Resource, req Request, id string, recoverOnly bool) (json.RawMessage, error) {
	var payload ChatPayload
	if strict(req.Payload, &payload) != nil || !payload.Valid() {
		return nil, ErrInvalid
	}
	path := chatPath(cfg, r.ID)
	preserveIntent := func() error {
		if err := storeChatTopic(chatTopicPath(path, id), payload.Topic); err != nil {
			return err
		}
		if payload.ExpectReply {
			marker := chatReplyRequestPath(path, id)
			if err := privateDir(filepath.Dir(marker)); err != nil {
				return ErrUnavailable
			}
			return save(marker, true)
		}
		return nil
	}
	receipt, err := appendMailboxNote(ctx, path, coordinatorNote{
		ID: id, Peer: req.Peer, Resource: r.ID, Text: payload.Text,
		MessageID: payload.MessageID, ReplyTo: payload.ReplyTo, DeliveryOnly: payload.DeliveryOnly,
	}, recoverOnly, preserveIntent, true)
	if err != nil || payload.Topic == nil {
		return receipt, err
	}
	topic, err := loadChatTopic(chatTopicPath(path, id))
	if err != nil || !SameChatTopic(payload.Topic, topic) {
		return nil, ErrUnavailable
	}
	return answer(map[string]any{"status": "completed", "messageId": id, "topic": topic})
}

type ChatNote struct {
	ReceivedAt   time.Time       `json:"receivedAt"`
	ID           string          `json:"id"`
	Text         string          `json:"text"`
	MessageID    string          `json:"messageId"`
	ReplyTo      string          `json:"replyTo,omitempty"`
	Attachment   *ChatAttachment `json:"attachment,omitempty"`
	DeliveryOnly bool            `json:"deliveryOnly,omitempty"`
	ExpectReply  bool            `json:"expectReply,omitempty"`
	Question     string          `json:"question,omitempty"`
	Topic        *ChatTopic      `json:"topic,omitempty"`
}

type ChatResult struct {
	Messages  []ChatNote `json:"messages"`
	Truncated bool       `json:"truncated,omitempty"`
}

func ChatInbox(ctx context.Context, cfg Config, resource, peer, after, replyTo string, waitSeconds int) (ChatResult, error) {
	return chatInbox(ctx, cfg, resource, peer, after, replyTo, waitSeconds, time.Time{})
}

// ManagedChatInbox also covers the first read, before a receiver has a cursor.
// The owner's enrollment time fences responses to any preceding notes.
func ManagedChatInbox(ctx context.Context, cfg Config, resource, peer, after string, enrolledAt time.Time) (ChatResult, error) {
	if after != "" {
		return ChatInbox(ctx, cfg, resource, peer, after, "", 0)
	}
	return chatInbox(ctx, cfg, resource, peer, "", "", 0, enrolledAt)
}

func chatInbox(ctx context.Context, cfg Config, resource, peer, after, replyTo string, waitSeconds int, since time.Time) (ChatResult, error) {
	var result ChatResult
	if waitSeconds < 0 || waitSeconds > inboxWaitMaxSeconds || (after != "" && !identifier.MatchString(after)) || (replyTo != "" && !identifier.MatchString(replyTo)) {
		return result, ErrInvalid
	}
	path := chatPath(cfg, resource)
	deadline := time.NewTimer(time.Duration(waitSeconds) * time.Second)
	defer deadline.Stop()
	scanAfter := after
	var sawGap bool
	for {
		wake, release := coordinatorInboxWakes.subscribe(path)
		box, err := readMailbox(path)
		if err != nil {
			release()
			return result, err
		}
		// Keep the archive read within this live snapshot. Eviction can
		// publish newer archive entries while this reader is paging.
		var through string
		if box.Truncated && len(box.Messages) > 0 {
			through = chatHistoryKey(box.Messages[len(box.Messages)-1])
		}
		// Scope before interpreting the cursor. A replaced binding cannot read
		// messages sent by the previous binding's peer.
		notes := box.Messages[:0]
		for _, note := range box.Messages {
			if note.Peer == peer && (since.IsZero() || !note.ReceivedAt.Before(since)) {
				notes = append(notes, note)
			}
		}
		box.Messages = notes
		switch {
		case !since.IsZero() && box.Truncated:
			box, err = continueChatInbox(ctx, path, peer, since.UTC().Format(chatHistoryTimestamp), through, "", box)
		case scanAfter != "" && box.Truncated:
			box, err = resumeChatInbox(ctx, path, peer, scanAfter, through, replyTo, box)
		case replyTo != "" && box.Truncated:
			box, err = continueChatInbox(ctx, path, peer, "", through, replyTo, box)
			if err == nil {
				box.Truncated, err = chatHistoryIncomplete(path, true)
			}
		default:
			box = box.after(scanAfter)
		}
		if err != nil {
			release()
			return result, err
		}
		sawGap = sawGap || box.Truncated
		result = ChatResult{Messages: make([]ChatNote, 0, len(box.Messages)), Truncated: sawGap}
		for _, note := range box.Messages {
			if replyTo == "" || note.ReplyTo == replyTo {
				result.Messages = append(result.Messages, chatNoteView(cfg, note, true))
			}
		}
		// Once caught up, an open correlated wait can continue from the
		// last observed live item even when that item wasn't a match.
		if replyTo != "" && len(result.Messages) == 0 && len(notes) > 0 {
			scanAfter = notes[len(notes)-1].ID
		}

		if waitSeconds == 0 || len(result.Messages) > 0 {
			release()
			return result, ctx.Err()
		}
		select {
		case <-ctx.Done():
			release()
			return result, ctx.Err()
		case <-deadline.C:
			release()
			return result, nil
		case <-wake:
			release()
		}
	}
}

// Keep inline reply intent outside the note snapshot so an older helper
// can still read the mailbox during a downgrade.
func chatReplyRequestPath(path, id string) string {
	return filepath.Join(filepath.Dir(path), "reply-requests", id+".json")
}

func chatNoteView(cfg Config, note coordinatorNote, includeReplyIntent bool) ChatNote {
	message := ChatNote{ID: note.ID, Text: note.Text, MessageID: note.MessageID,
		ReplyTo: note.ReplyTo, ReceivedAt: note.ReceivedAt, Attachment: note.Attachment, DeliveryOnly: note.DeliveryOnly}
	message.Topic, _ = loadChatTopic(chatTopicPath(chatPath(cfg, note.Resource), note.ID))
	if includeReplyIntent {
		if note.Attachment != nil {
			message.ExpectReply, message.Question = chatFileReplyRequest(cfg, note.Resource, note.Peer, note)
		} else if note.ReplyTo != "" {
			raw, err := os.ReadFile(chatReplyRequestPath(chatPath(cfg, note.Resource), note.ID))
			var requested bool
			message.ExpectReply = err == nil && strict(raw, &requested) == nil && requested
		}
	}
	return message
}
