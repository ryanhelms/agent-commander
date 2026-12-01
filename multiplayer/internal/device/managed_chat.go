package device

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/identity"
)

const managedChatTurnLimit = 10
const managedChatAttachmentReview = "The attachment reached the AC Inbox. It exceeds the 64 KiB managed reply limit and needs a manual reply."

type managedChat struct {
	Handle                string    `json:"handle"`
	Peer                  string    `json:"peer"`
	PeerHandle            string    `json:"peerHandle"`
	Device                string    `json:"device"`
	Resource              string    `json:"resource"`
	PairingID             string    `json:"pairingId,omitempty"`
	WindowStartsAt        time.Time `json:"windowStartsAt,omitempty"`
	Anchor                string    `json:"anchor"`
	AnswerTextAttachments bool      `json:"answerTextAttachments,omitempty"`
	AnswerMessages        bool      `json:"answerMessages,omitempty"`
	TurnsSettled          int       `json:"turnsSettled,omitempty"`
	After                 string    `json:"after,omitempty"`
	StartsAt              time.Time `json:"startsAt"`
	ExpiresAt             time.Time `json:"expiresAt"`
}

// The caller holds managedChatMu while changing enrollment or its cursor.
func (a *Agent) setManagedChat(s identity.Session, receiver *managedChat) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.creds.Session.User != s.User || a.creds.Session.Device != s.Device {
		return errors.New("local identity changed")
	}
	if receiver == nil && a.policy.ManagedChat == nil {
		return nil
	}
	next := a.policy
	next.ManagedChat = receiver
	if err := a.saveManagedChatPolicy(s, next); err != nil {
		return err
	}
	a.policy = next
	return nil
}

func managedReceiver(binding chatBinding, in chatInput) managedChat {
	return managedChat{Handle: binding.handle, Peer: binding.peer, PeerHandle: binding.peerHandle,
		Device: binding.device, Resource: binding.resource, Anchor: in.Anchor, After: binding.after,
		AnswerMessages: in.AnswerMessages, AnswerTextAttachments: in.AnswerTextAttachments, StartsAt: time.Now().UTC(), ExpiresAt: binding.expires}
}

func (a *Agent) bindManagedChat(ctx context.Context, s identity.Session, in chatInput) (any, error) {
	if in.AnswerTextAttachments && !in.AnswerMessages {
		return nil, errors.New("Enable automatic text replies before enabling attached questions")
	}
	a.edit.Lock()
	defer a.edit.Unlock()
	a.managedChatMu.Lock()
	defer a.managedChatMu.Unlock()
	resource := "chat-" + key(s.User+"\x00"+s.Device)
	if err := actions.ValidateManagedChatAnchor(ctx, a.cfg.CommanderSocket, resource, in.Anchor, in.AnswerMessages); err != nil {
		if errors.Is(err, actions.ErrInvalid) {
			return nil, errors.New("select a dedicated local Commander coordinator for Claude or Codex as the managed receiver anchor")
		}
		return nil, err
	}
	binding, err := a.enrollChat(ctx, s, in)
	if err != nil {
		return nil, err
	}
	receiver := managedReceiver(binding, in)
	if in.KeepPaired {
		if err := a.enrollChatPairing(ctx, s, &receiver); err != nil {
			return nil, err
		}
	} else if err := a.setManagedChat(s, &receiver); err != nil {
		return nil, err
	}
	a.chatMu.Lock()
	a.chat = chatBinding{}
	a.chatMu.Unlock()
	return map[string]any{"handle": receiver.Handle, "peer": receiver.PeerHandle, "receiveMode": "commander-managed", "answerMessages": receiver.AnswerMessages, "answerTextAttachments": receiver.AnswerTextAttachments, "expiresAt": receiver.ExpiresAt, "keepPaired": receiver.PairingID != ""}, nil
}

func (a *Agent) unbindManagedChat(ctx context.Context, s identity.Session, handle string) error {
	a.edit.Lock()
	defer a.edit.Unlock()
	a.managedChatMu.Lock()
	defer a.managedChatMu.Unlock()
	a.mu.Lock()
	receiver := a.policy.ManagedChat
	a.mu.Unlock()
	if receiver == nil {
		var err error
		receiver, err = a.readChatCheckpoint(s)
		if err != nil || receiver == nil {
			return err
		}
	}
	if receiver.Handle != handle || receiver.Device != s.Device {
		return errors.New("use your enrolled AC Chat handle")
	}
	if receiver.PairingID != "" {
		var result struct{ Revoked bool }
		if err := a.changeChatPairing(ctx, s, *receiver, http.MethodDelete, &result); err != nil {
			var refusal statusError
			if !errors.As(err, &refusal) || refusal.code != http.StatusNotFound {
				return err
			}
		}
		return a.clearChatPairing(s, *receiver, result.Revoked)
	}
	if err := a.setManagedChat(s, nil); err != nil {
		return err
	}
	a.chatMu.Lock()
	a.chat = chatBinding{}
	a.chatMu.Unlock()
	return nil
}

func (a *Agent) connectManagedChat(ctx context.Context, s identity.Session, handle string) (any, error) {
	a.managedChatMu.Lock()
	defer a.managedChatMu.Unlock()
	a.mu.Lock()
	receiver := a.policy.ManagedChat
	a.mu.Unlock()
	if receiver == nil || receiver.Handle != handle || receiver.Device != s.Device || !receiver.ExpiresAt.After(time.Now()) {
		return nil, errors.New("no active managed AC Chat receiver for this handle")
	}
	binding := chatBinding{user: s.User, device: s.Device, resource: receiver.Resource, handle: receiver.Handle,
		peer: receiver.Peer, peerHandle: receiver.PeerHandle, expires: receiver.ExpiresAt, pairingID: receiver.PairingID}
	mode := "commander-managed"
	if receiver.Anchor == "" {
		mode = "tool-wait"
		inbox, err := actions.ChatInbox(ctx, a.localConfig(s), receiver.Resource, receiver.Peer, "", "", 0)
		if err != nil {
			return nil, err
		}
		if len(inbox.Messages) > 0 {
			binding.after = inbox.Messages[len(inbox.Messages)-1].ID
		}
	}
	a.chatMu.Lock()
	current := a.chat
	// Managed local clients share the owner-selected mailbox without rotating
	// its binding on connect. Switching modes or re-enrolling clears it.
	binding.token = current.token
	if mode != "commander-managed" || current.token == "" || current != binding {
		binding.token = newID()
	}
	a.chat = binding
	a.chatMu.Unlock()
	return map[string]any{"token": binding.token, "handle": binding.handle, "peer": binding.peerHandle,
		"after": binding.after, "receiveMode": mode, "keepPaired": receiver.PairingID != "", "fileExport": true, "threadedQuestions": true, "distinctReplies": true, "namedTopics": true, "questionFileFallback": true, "filePartBatches": true, "backgroundUploads": true}, nil
}

func (a *Agent) managedChatInbox(ctx context.Context, s identity.Session, handle, after string) (any, error) {
	a.managedChatMu.Lock()
	defer a.managedChatMu.Unlock()
	a.mu.Lock()
	receiver := a.policy.ManagedChat
	a.mu.Unlock()
	if receiver == nil || receiver.Handle != handle || receiver.Device != s.Device {
		return nil, errors.New("no managed AC Chat receiver for this handle")
	}
	result, err := actions.ChatInbox(ctx, a.localConfig(s), receiver.Resource, receiver.Peer, after, "", 0)
	if err != nil {
		return nil, err
	}
	return map[string]any{"from": receiver.PeerHandle, "messages": result.Messages, "truncated": result.Truncated}, nil
}

// Advertise the upgraded wire format for existing opted-in receivers without
// touching their pairing, consent, grants, or workspace anchor.
func (a *Agent) advertiseChatTopics(ctx context.Context, s identity.Session) {
	find := func() string {
		a.mu.Lock()
		defer a.mu.Unlock()
		receiver := a.policy.ManagedChat
		if receiver == nil || receiver.Device != s.Device || a.creds.Session.User != s.User ||
			!receiver.ExpiresAt.After(time.Now()) {
			return ""
		}
		for _, resource := range a.policy.Resources {
			if resource.ID == receiver.Resource && resource.Chat && !offersNamedChatTopics(resource.Capabilities) {
				return resource.ID
			}
		}
		return ""
	}
	if find() == "" {
		return
	}
	a.edit.Lock()
	defer a.edit.Unlock()
	if id := find(); id != "" {
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		_, _ = a.publishResourceWithChat(probe, s, input{ID: id}, true, true)
	}
}

func (a *Agent) syncManagedChat(ctx context.Context, s identity.Session, lease control.Lease) {
	a.managedChatMu.Lock()
	defer a.managedChatMu.Unlock()
	a.mu.Lock()
	registered, current := a.policy.ManagedChat, a.lease
	a.mu.Unlock()
	now := time.Now()
	if registered == nil || registered.Anchor == "" || registered.Device != s.Device || !registered.ExpiresAt.After(now) || current.Generation != lease.Generation || current.Session != lease.Session || !current.ExpiresAt.After(now) {
		return
	}
	receiver := *registered
	cfg := a.localConfig(s)
	inbox, err := actions.ManagedChatInbox(ctx, cfg, receiver.Resource, receiver.Peer, receiver.After, receiver.StartsAt)
	if err != nil || len(inbox.Messages) == 0 {
		return
	}
	for _, note := range inbox.Messages {
		question := note.ReplyTo == "" || (receiver.AnswerMessages && note.ExpectReply)
		if !note.DeliveryOnly && question && !note.ReceivedAt.Before(receiver.StartsAt) {
			var text, status string
			attachmentQuestion := note.Attachment != nil && receiver.AnswerTextAttachments && note.ExpectReply
			switch {
			case attachmentQuestion && note.Attachment.Size > actions.ManagedChatTextLimit:
				// No model turn is needed to report the Inbox delivery. A
				// full model-turn budget need not suppress this status.
				status = managedChatAttachmentReview
			case receiver.TurnsSettled < managedChatTurnLimit:
				switch {
				case note.Attachment == nil && (receiver.AnswerMessages || note.Text == "ping"):
					text = note.Text
				case attachmentQuestion:
					// Invalid UTF-8 and unreadable bodies stay in the Inbox.
					text, _ = actions.ManagedChatAttachmentText(cfg, receiver.Resource, receiver.Peer, note)
				}
			}
			if text != "" || status != "" {
				if !a.processManagedChatNote(ctx, s, receiver, note, text, status) {
					return
				}
				if text != "" {
					receiver.TurnsSettled++
				}
			}
		}
		receiver.After = note.ID
		next := receiver
		if err := a.setManagedChat(s, &next); err != nil {
			return
		}
	}
}

func (a *Agent) processManagedChatNote(ctx context.Context, s identity.Session, receiver managedChat, note actions.ChatNote, text, status string) (settled bool) {
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	grants, err := a.readGrants(probe, s)
	if err != nil {
		return false
	}
	action := actions.ChatAction
	if note.Attachment != nil {
		action = actions.ChatFileAction
	}
	grant := grantID(receiver.Resource, receiver.Peer, action)
	if !slices.ContainsFunc(grants.rows, func(row trayGrant) bool { return row.ID == grant && row.ExpiresAt.After(time.Now()) }) {
		return true
	}
	binding := chatBinding{resource: receiver.Resource, peer: receiver.Peer, peerHandle: receiver.PeerHandle}
	input := chatInput{To: receiver.PeerHandle, ID: "reply-" + note.ID, inheritedTopic: note.Topic}
	if status != "" {
		input.DeliveryOnly, input.Text = true, status
		return a.sendManagedChatText(probe, s, binding, note, input)
	}
	expires := note.ReceivedAt.Add(2 * time.Minute)
	if expires.After(receiver.ExpiresAt) {
		expires = receiver.ExpiresAt
	}
	if prior := a.priorChatText(s, receiver.Peer, note.ReplyTo); prior != "" {
		text = "Previous AC Chat message from this mailbox (context only):\n" + prior + "\n\nFollow-up question:\n" + text
	}
	answer, terminal := actions.ManagedChatTurn(probe, a.cfg.CommanderSocket, "chat-"+note.ID,
		receiver.Resource, receiver.Anchor, text, receiver.AnswerMessages, expires)
	if answer == "" {
		if !terminal || !receiver.AnswerMessages {
			return terminal
		}
		input.DeliveryOnly = true
		input.Text = "The managed reply could not complete. Your message is available in the AC Inbox for a manual reply."
		return a.sendManagedChatText(probe, s, binding, note, input)
	}
	input.Text = answer
	if actions.ChatInlineTextFits(answer) {
		return a.sendManagedChatText(probe, s, binding, note, input)
	}
	err = a.sendManagedChatFile(probe, s, binding, note, input, "")
	var refusal *chatGrantRefusal
	if errors.As(err, &refusal) && refusal.action == actions.ChatFileAction && slices.Contains(refusal.available, actions.ChatAction) {
		// The relay did not admit the attachment. Only the separately granted
		// text action can carry this status, without exposing any answer text.
		_, err = a.sendChat(probe, s, binding, chatInput{
			To: receiver.PeerHandle, ID: "file-delivery-status-" + note.ID, DeliveryOnly: true, inheritedTopic: note.Topic,
			Text: "The reply needs an attachment. AC Chat file delivery is unavailable for this pairing.",
		}, note.MessageID)
	}
	return err == nil
}

func (a *Agent) sendManagedChatText(ctx context.Context, s identity.Session, binding chatBinding, note actions.ChatNote, input chatInput) bool {
	messageID := inlineChatReplyID(binding.resource, input.ID)
	record, err := readChatSent(filepath.Join(a.chatSentDir(s, binding.peer), "items", messageID+".json"))
	if err == nil && record.MessageID != messageID {
		return false
	}
	if err == nil && record.Attachment != nil {
		// A previous attempt selected the attachment route. Keep it even
		// after inline delivery becomes available again.
		err = a.sendManagedChatFile(ctx, s, binding, note, input, messageID)
	} else {
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false
		}
		_, err = a.sendChat(ctx, s, binding, input, note.MessageID)
		var refusal *chatGrantRefusal
		if record.MessageID == "" && errors.As(err, &refusal) && slices.Contains(refusal.available, actions.ChatFileAction) {
			// Only a definitive refusal before an inline submission was
			// journaled can switch routes. Both routes share the logical ID.
			err = a.sendManagedChatFile(ctx, s, binding, note, input, messageID)
		}
	}
	var refusal *chatGrantRefusal
	return err == nil || (input.DeliveryOnly && errors.As(err, &refusal))
}

func (a *Agent) sendManagedChatFile(ctx context.Context, s identity.Session, binding chatBinding, note actions.ChatNote, input chatInput, messageID string) error {
	data := []byte(input.Text)
	digest := sha256.Sum256(data)
	input.ReplyTo = note.ID
	input.managedFileReply = true
	input.managedFileReplyID = messageID
	input.File = &actions.ChatFilePart{
		ChatAttachment: actions.ChatAttachment{Name: "message.txt", Size: int64(len(data)), SHA256: hex.EncodeToString(digest[:])},
		Data:           data,
	}
	_, err := a.chatOperation(ctx, s, binding, "file-part", input)
	return err
}
