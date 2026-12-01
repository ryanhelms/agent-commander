package device

import (
	"context"
	"errors"

	"agentcommander.network/hostkit"
	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/identity"
)

var errManagedFilePending = errors.New("managed AC Chat reply is awaiting verified file delivery")

// Each generated reply fits one file part. The pending inbox item owns its
// staged bytes and attempt through helper restarts and pairing renewal.
type managedChatFileReply struct {
	InboxID    string                 `json:"inboxId"`
	MessageID  string                 `json:"messageId"`
	Attachment actions.ChatAttachment `json:"attachment"`
	Text       string                 `json:"text"`
	Attempt    int                    `json:"attempt,omitempty"`
}

func newManagedFileReply(binding chatBinding, note actions.ChatNote, text, messageID string) managedChatFileReply {
	if messageID == "" {
		messageID = implicitChatFileReplyID(binding.resource, note.ID)
	}
	return managedChatFileReply{InboxID: note.ID, MessageID: messageID, Text: text,
		Attachment: actions.ChatAttachment{Name: actions.ChatTextAttachmentName, Size: int64(len(text)), SHA256: key(text)}}
}

func (r managedChat) fileReplyFor(id string) *managedChatFileReply {
	for i := range r.FileReplies {
		if r.FileReplies[i].InboxID == id {
			return &r.FileReplies[i]
		}
	}
	return nil
}

func (a *Agent) stageManagedFileReply(ctx context.Context, s identity.Session, receiver *managedChat, binding chatBinding, note actions.ChatNote, text, messageID string) error {
	staged := newManagedFileReply(binding, note, text, messageID)
	if len(text) > hostkit.ManagedChatReplyMaxBytes || !matchesManagedFileReply(&staged.Attachment, []byte(text)) {
		return actions.ErrInvalid
	}
	part, err := a.chatFilePartStatus(ctx, s, binding, staged.MessageID, 0, staged.Attempt)
	if err == nil && part.Status == "unsubmitted" {
		// Continue reporting an explicitly unavailable route before the first
		// submission. A temporary allowance problem keeps the staged reply.
		_, _, err = a.resolveChatRecipient(ctx, s, binding, actions.ChatFileAction)
		var refusal *chatGrantRefusal
		if errors.As(err, &refusal) && refusal.code != "grant-expired" && refusal.code != "grant-exhausted" {
			return refusal
		}
	}
	next := receiver.clone()
	next.FileReplies = append(next.FileReplies, staged)
	if err := a.persistManagedReceiver(s, &next); err != nil {
		return err
	}
	*receiver = next.clone()
	return errManagedFilePending
}

func (a *Agent) advanceManagedFileReply(ctx context.Context, s identity.Session, receiver *managedChat, binding chatBinding, note actions.ChatNote, staged managedChatFileReply) error {
	legacyID := implicitChatFileReplyID(binding.resource, note.ID)
	fallbackID := inlineChatReplyID(binding.resource, "reply-"+note.ID)
	if staged.InboxID != note.ID || (staged.MessageID != legacyID && staged.MessageID != fallbackID) ||
		staged.Attempt < 0 || len(staged.Text) > hostkit.ManagedChatReplyMaxBytes ||
		!matchesManagedFileReply(&staged.Attachment, []byte(staged.Text)) {
		return actions.ErrInvalid
	}
	part, err := a.chatFilePartStatus(ctx, s, binding, staged.MessageID, 0, staged.Attempt)
	if err != nil {
		return err
	}
	if part.Attachment != nil {
		if *part.Attachment != staged.Attachment || !actions.SameChatTopic(part.Topic, note.Topic) {
			return actions.ErrConflict
		}
		// The send journal already archived the verified bytes for follow-ups.
		// Settling the inbox cursor removes the staged copy in the same write.
		return nil
	}
	if part.Retryable {
		next := receiver.clone()
		next.fileReplyFor(note.ID).Attempt++
		if err := a.persistManagedReceiver(s, &next); err != nil {
			return err
		}
		*receiver = next.clone()
		return errManagedFilePending
	}
	if part.Status == "unsubmitted" || part.Status == "unconfirmed" {
		if err := a.submitManagedFileReply(ctx, s, binding, note, staged); err != nil {
			return err
		}
	}
	return errManagedFilePending
}

func (a *Agent) submitManagedFileReply(ctx context.Context, s identity.Session, binding chatBinding, note actions.ChatNote, reply managedChatFileReply) error {
	_, err := a.sendChatFilePart(ctx, s, binding, chatInput{
		To: binding.peerHandle, ID: "reply-" + note.ID, ReplyTo: note.ID, Attempt: reply.Attempt,
		managedFileReply: true, managedFileReplyID: reply.MessageID,
		File: &actions.ChatFilePart{ChatAttachment: reply.Attachment, Data: []byte(reply.Text)},
	}, nil)
	return err
}
