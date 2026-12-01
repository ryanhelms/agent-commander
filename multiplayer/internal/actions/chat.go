package actions

import (
	"context"
	"encoding/json"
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
}

func (p ChatPayload) Valid() bool {
	encoded, _ := json.Marshal(p.Text)
	return strings.TrimSpace(p.Text) != "" && len(encoded) <= 4096 &&
		identifier.MatchString(p.MessageID) && (p.ReplyTo == "" || identifier.MatchString(p.ReplyTo))
}

func chatPath(cfg Config, resource string) string {
	return filepath.Join(cfg.StateDir, "chat", hash([]byte(resource)), "messages.json")
}

func chatMessage(ctx context.Context, cfg Config, r Resource, req Request, id string, recoverOnly bool) (json.RawMessage, error) {
	var payload ChatPayload
	if strict(req.Payload, &payload) != nil || !payload.Valid() {
		return nil, ErrInvalid
	}
	return appendMailboxNote(ctx, chatPath(cfg, r.ID), coordinatorNote{
		ID: id, Peer: req.Peer, Resource: r.ID, Text: payload.Text,
		MessageID: payload.MessageID, ReplyTo: payload.ReplyTo, DeliveryOnly: payload.DeliveryOnly,
	}, recoverOnly, nil, true)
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
	var result ChatResult
	if waitSeconds < 0 || waitSeconds > inboxWaitMaxSeconds || (after != "" && !identifier.MatchString(after)) || (replyTo != "" && !identifier.MatchString(replyTo)) {
		return result, ErrInvalid
	}
	path := chatPath(cfg, resource)
	deadline := time.NewTimer(time.Duration(waitSeconds) * time.Second)
	defer deadline.Stop()
	checkArchive := replyTo != "" && after == ""
	for {
		wake, release := coordinatorInboxWakes.subscribe(path)
		box, err := readMailbox(path)
		if err != nil {
			release()
			return result, err
		}
		// Scope before interpreting the cursor. A replaced binding cannot read
		// messages sent by the previous binding's peer.
		notes := box.Messages[:0]
		for _, note := range box.Messages {
			if note.Peer == peer {
				notes = append(notes, note)
			}
		}
		box.Messages = notes
		if after != "" && replyTo == "" && box.Truncated {
			box, err = resumeChatInbox(ctx, path, peer, after, box)
			if err != nil {
				release()
				return result, err
			}
		} else {
			box = box.after(after)
		}
		result = ChatResult{Messages: make([]ChatNote, 0, len(box.Messages)), Truncated: box.Truncated}
		for _, note := range box.Messages {
			if replyTo != "" && note.ReplyTo != replyTo {
				continue
			}
			message := chatNoteView(cfg, note, true)
			result.Messages = append(result.Messages, message)
		}
		if checkArchive && box.Truncated && len(result.Messages) == 0 {
			checkArchive = false
			note, found, err := archivedChatReply(ctx, path, peer, replyTo)
			if err != nil {
				release()
				return result, err
			}
			if found {
				result.Messages = append(result.Messages, chatNoteView(cfg, note, true))
			}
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

func chatNoteView(cfg Config, note coordinatorNote, includeReplyIntent bool) ChatNote {
	message := ChatNote{ID: note.ID, Text: note.Text, MessageID: note.MessageID,
		ReplyTo: note.ReplyTo, ReceivedAt: note.ReceivedAt, Attachment: note.Attachment, DeliveryOnly: note.DeliveryOnly}
	if includeReplyIntent && note.Attachment != nil && note.ReplyTo == "" {
		message.ExpectReply = chatFileExpectsReply(cfg, note.Resource, note.Peer, note)
	}
	return message
}
