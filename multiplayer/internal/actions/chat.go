package actions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const ChatAction = "chat.message"

type ChatPayload struct {
	Text         string `json:"text"`
	MessageID    string `json:"messageId"`
	ReplyTo      string `json:"replyTo,omitempty"`
	DeliveryOnly bool   `json:"deliveryOnly,omitempty"`
	ExpectReply  bool   `json:"expectReply,omitempty"`
}

func (p ChatPayload) Valid() bool {
	return ChatInlineTextFits(p.Text) && identifier.MatchString(p.MessageID) &&
		(p.ReplyTo == "" || identifier.MatchString(p.ReplyTo)) &&
		(!p.ExpectReply || (p.ReplyTo != "" && !p.DeliveryOnly))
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
	var preserveIntent func() error
	if payload.ExpectReply {
		preserveIntent = func() error {
			marker := chatReplyRequestPath(path, id)
			if err := privateDir(filepath.Dir(marker)); err != nil {
				return ErrUnavailable
			}
			return save(marker, true)
		}
	}
	return appendMailboxNote(ctx, path, coordinatorNote{
		ID: id, Peer: req.Peer, Resource: r.ID, Text: payload.Text,
		MessageID: payload.MessageID, ReplyTo: payload.ReplyTo, DeliveryOnly: payload.DeliveryOnly,
	}, recoverOnly, preserveIntent, true)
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
	if includeReplyIntent {
		if note.Attachment != nil {
			message.ExpectReply = chatFileExpectsReply(cfg, note.Resource, note.Peer, note)
		} else if note.ReplyTo != "" {
			raw, err := os.ReadFile(chatReplyRequestPath(chatPath(cfg, note.Resource), note.ID))
			var requested bool
			message.ExpectReply = err == nil && strict(raw, &requested) == nil && requested
		}
	}
	return message
}
