package device

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/identity"
)

type chatBinding struct {
	user, device, resource, handle, peer, peerHandle, token, after string
	expires                                                        time.Time
	pairingID                                                      string
	friendMode                                                     bool
}

const maxChatFileWindow = 4

type chatInput struct {
	managedFileReply      bool   // owner-local receiver only
	managedFileReplyID    string // preserves the inline identity on file fallback
	inheritedTopic        *actions.ChatTopic
	As                    string                 `json:"as,omitempty"`
	Peer                  string                 `json:"peer,omitempty"`
	Anchor                string                 `json:"anchor,omitempty"`
	File                  *actions.ChatFilePart  `json:"file,omitempty"`
	Files                 []actions.ChatFilePart `json:"files,omitempty"`
	FromPart              int64                  `json:"fromPart,omitempty"`
	Attempt               int                    `json:"attempt,omitempty"`
	PartCount             int                    `json:"partCount,omitempty"`
	Before                string                 `json:"before,omitempty"`
	Limit                 int                    `json:"limit,omitempty"`
	Offset                int64                  `json:"offset,omitempty"`
	SavePath              string                 `json:"savePath,omitempty"`
	ExpectedSHA256        string                 `json:"expectedSha256,omitempty"`
	BatchBytes            int64                  `json:"batchBytes,omitempty"`
	AnswerTextAttachments bool                   `json:"answerTextAttachments,omitempty"`
	AnswerMessages        bool                   `json:"answerMessages,omitempty"`
	KeepPaired            bool                   `json:"keepPaired,omitempty"`
	DeliveryOnly          bool                   `json:"deliveryOnly,omitempty"`
	Question              string                 `json:"question,omitempty"`
	ExpectReply           bool                   `json:"expectReply,omitempty"`
	AllowFrom             string                 `json:"allowFrom,omitempty"`
	To                    string                 `json:"to,omitempty"`
	Text                  string                 `json:"text,omitempty"`
	ID                    string                 `json:"id,omitempty"`
	After                 string                 `json:"after,omitempty"`
	WaitSeconds           int                    `json:"waitSeconds,omitempty"`
	MessageID             string                 `json:"messageId,omitempty"`
	ReplyTo               string                 `json:"replyTo,omitempty"`
	ReplyID               string                 `json:"replyId,omitempty"`
	Topic                 string                 `json:"topic,omitempty"`
	UploadPath            string                 `json:"uploadPath,omitempty"`
	UploadName            string                 `json:"uploadName,omitempty"`
}

var errChatBinding = errors.New("bind this AC Chat session first")

func (a *Agent) activeChat(s identity.Session, token string) (chatBinding, error) {
	a.chatMu.Lock()
	defer a.chatMu.Unlock()
	binding := a.chat
	if token != "" && subtle.ConstantTimeCompare([]byte(binding.token), []byte(token)) != 1 {
		binding = a.friendChatBindings[token]
	}
	if token == "" || subtle.ConstantTimeCompare([]byte(binding.token), []byte(token)) != 1 ||
		binding.user != s.User || binding.device != s.Device || !binding.expires.After(time.Now()) {
		return chatBinding{}, errChatBinding
	}
	return binding, nil
}

func (a *Agent) enrollChat(ctx context.Context, s identity.Session, in chatInput) (chatBinding, error) {
	if !idPattern.MatchString(in.As) || !idPattern.MatchString(in.AllowFrom) || in.As == in.AllowFrom {
		return chatBinding{}, errors.New("provide your signed-in handle and one different peer handle")
	}

	var owner, peer control.User
	if err := a.remote(ctx, s, "GET", "/v1/profile", nil, &owner); err != nil {
		return chatBinding{}, err
	}
	if owner.Handle != in.As || owner.User != s.User {
		return chatBinding{}, errors.New("chat handle must match the signed-in relay identity")
	}
	if err := a.remote(ctx, s, "GET", "/v1/users/"+url.PathEscape(in.AllowFrom), nil, &peer); err != nil {
		return chatBinding{}, err
	}
	var social struct{ Friends []Friend }
	if err := a.remote(ctx, s, "GET", "/v1/friends", nil, &social); err != nil {
		return chatBinding{}, err
	}
	if !slices.ContainsFunc(social.Friends, func(friend Friend) bool {
		return friend.User == peer.User && friend.Status == "accepted"
	}) {
		return chatBinding{}, errors.New("pair with the peer on this relay before binding AC Chat")
	}

	resource := ownerChatResource(s)
	_, err := a.publishResourceWithChat(ctx, s, input{
		ID: resource, Name: owner.Handle + " AC Chat", Kind: "agent", Target: resource,
	}, false, true)
	if err != nil {
		return chatBinding{}, err
	}
	// An explicit new peer replaces the previous grant on this mailbox.
	config := a.localConfig(s)
	for _, grant := range config.Grants {
		if grant.Resource == resource && (grant.Action == actions.ChatAction || grant.Action == actions.ChatFileAction) && grant.Peer != peer.User && grant.Group == "" {
			if err := a.grant(ctx, s, input{ID: grant.ID}, true); err != nil {
				return chatBinding{}, err
			}
		}
	}
	inbox, err := actions.ChatInbox(ctx, config, resource, peer.User, "", "", 0)
	if err != nil {
		return chatBinding{}, err
	}
	binding := chatBinding{
		user: s.User, device: s.Device, resource: resource, handle: owner.Handle,
		peer: peer.User, peerHandle: peer.Handle, token: newID(),
		expires: time.Now().UTC().Add(24 * time.Hour),
	}
	if !in.KeepPaired {
		if err := a.grant(ctx, s, input{
			Resource: resource, Handle: peer.Handle, Capability: actions.ChatAction, Approval: "auto", ExpiresAt: binding.expires,
		}, false); err != nil {
			return chatBinding{}, err
		}
		if err := a.grant(ctx, s, input{
			Resource: resource, Handle: peer.Handle, Capability: actions.ChatFileAction, Approval: "auto",
			ExpiresAt: binding.expires, MaxUses: control.ChatFileUses,
		}, false); err != nil {
			return chatBinding{}, err
		}
	}
	if len(inbox.Messages) > 0 {
		binding.after = inbox.Messages[len(inbox.Messages)-1].ID
	}
	return binding, nil
}

func (a *Agent) bindChat(ctx context.Context, s identity.Session, in chatInput) (any, error) {
	a.edit.Lock()
	defer a.edit.Unlock()
	a.managedChatMu.Lock()
	defer a.managedChatMu.Unlock()
	binding, err := a.enrollChat(ctx, s, in)
	if err != nil {
		return nil, err
	}
	if in.KeepPaired {
		receiver := managedReceiver(binding, chatInput{})
		if err := a.enrollChatPairing(ctx, s, &receiver); err != nil {
			return nil, err
		}
		binding.expires, binding.pairingID = receiver.ExpiresAt, receiver.PairingID
	} else if err := a.setManagedChat(s, nil); err != nil {
		return nil, err
	}
	a.chatMu.Lock()
	a.chat = binding
	a.chatMu.Unlock()
	return map[string]any{"token": binding.token, "handle": binding.handle, "peer": binding.peerHandle,
		"after": binding.after, "keepPaired": binding.pairingID != "", "expiresAt": binding.expires, "fileExport": true, "fileQuestions": true, "threadedQuestions": true, "distinctReplies": true, "namedTopics": true, "questionFileFallback": true, "filePartBatches": true, "backgroundUploads": in.KeepPaired}, nil
}

func (a *Agent) sendChat(ctx context.Context, s identity.Session, binding chatBinding, in chatInput, replyTo string) (any, error) {
	if in.To != binding.peerHandle || !idPattern.MatchString(in.ID) {
		return nil, errors.New("provide the bound peer handle and a stable message ID")
	}
	messageID := inlineChatMessageID(binding, in.ID)
	if replyTo != "" {
		// A reply belongs to the retained inbox item, even after a rebind.
		messageID = inlineChatReplyID(binding.resource, in.ID)
	}
	if in.ReplyID != "" {
		messageID = explicitChatReplyID(binding, in.MessageID, in.ReplyID)
	}
	topic, err := chatSendTopic(s.User, binding.peer, in.Topic, in.inheritedTopic)
	if err != nil {
		return nil, err
	}
	payload := actions.ChatPayload{Text: in.Text, MessageID: messageID, ReplyTo: replyTo, DeliveryOnly: in.DeliveryOnly, ExpectReply: in.ExpectReply, Topic: topic}
	if !payload.Valid() {
		return nil, actions.ErrInvalid
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return a.submitChatPayload(ctx, s, binding, actions.ChatAction, messageID, messageID, "", raw, chatSentLocal{})
}

func inlineChatMessageID(binding chatBinding, id string) string {
	return key(binding.resource + "\x00" + binding.peer + "\x00message\x00" + id)
}

// An explicit question can use the peer's existing file grant when inline
// delivery was definitively unavailable before the original send.
func (a *Agent) sendChatQuestion(ctx context.Context, s identity.Session, binding chatBinding, in chatInput) (any, error) {
	if in.To != binding.peerHandle || !idPattern.MatchString(in.ID) || in.DeliveryOnly ||
		!actions.ChatInlineTextFits(in.Text) || in.Attempt < 0 {
		return nil, actions.ErrInvalid
	}
	messageID := inlineChatMessageID(binding, in.ID)
	record, err := readChatSent(filepath.Join(a.chatSentDir(s, binding.peer), "items", messageID+".json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil && record.MessageID != messageID {
		return nil, actions.ErrUnavailable
	}

	// The original inline wire format already requests a turn for a new
	// conversational note. An explicit flag is only needed for attachments.
	if record.Attachment == nil {
		if in.Attempt > 0 {
			return nil, actions.ErrInvalid
		}
		inline := in
		inline.ExpectReply = false
		out, err := a.sendChat(ctx, s, binding, inline, "")
		var refusal *chatGrantRefusal
		if record.MessageID != "" || !errors.As(err, &refusal) ||
			(refusal.code != "action-not-granted" && refusal.code != "peer-not-offering") ||
			!slices.Contains(refusal.available, actions.ChatFileAction) {
			return out, err
		}
	}

	data := []byte(in.Text)
	digest := sha256.Sum256(data)
	attachment := actions.ChatAttachment{Name: actions.ChatTextAttachmentName, Size: int64(len(data)), SHA256: hex.EncodeToString(digest[:])}
	if (in.ExpectedSHA256 != "" || in.Attempt > 0) && in.ExpectedSHA256 != attachment.SHA256 {
		return nil, actions.ErrInvalid
	}
	topic, err := chatSendTopic(s.User, binding.peer, in.Topic, nil)
	if err != nil {
		return nil, err
	}
	part := actions.ChatFilePart{ChatAttachment: attachment, MessageID: messageID, ExpectReply: true, Topic: topic, Data: data}
	if !part.Valid() {
		return nil, actions.ErrInvalid
	}
	raw, err := json.Marshal(part)
	if err != nil {
		return nil, err
	}
	var previous string
	if in.Attempt > 0 {
		previous = chatFileOperation(messageID, 0, in.Attempt-1)
	}
	out, err := a.submitChatPayload(ctx, s, binding, actions.ChatFileAction,
		chatFileOperation(messageID, 0, in.Attempt), messageID, previous, raw, chatSentLocal{})
	if err != nil {
		return nil, err
	}
	out["fallback"] = actions.ChatFileAction
	out["attachment"] = attachment
	out["attempt"], out["parts"], out["nextPart"] = in.Attempt, 1, 1
	out["complete"], out["deliveryVerified"] = in.Attempt == 0, false
	out["expectReply"], out["automaticReply"] = true, "requires-peer-opt-in"
	return out, nil
}

func (a *Agent) resolveChatRecipient(ctx context.Context, s identity.Session, binding chatBinding, action string) (identity.Session, *control.Resource, error) {
	var catalog struct {
		Resources []control.Resource
		Directory []control.DirectoryResource
	}
	s, err := a.readWithRenewal(ctx, s, func(current identity.Session) error {
		return a.remote(ctx, current, http.MethodGet, "/v1/resources", nil, &catalog)
	})
	if err != nil {
		return s, nil, err
	}
	var destination *control.Resource
	for _, r := range catalog.Resources {
		if !matchesChatPeer(r, binding) || !slices.Contains(r.Actions, action) {
			continue
		}
		if destination != nil {
			return s, nil, errors.New("peer has more than one AC Chat device inbox")
		}
		destination = &r
	}
	if destination == nil {
		return s, nil, a.chatGrantError(ctx, s, binding, action, catalog.Directory)
	}
	return s, destination, nil
}

func (a *Agent) submitChatPayload(ctx context.Context, s identity.Session, binding chatBinding, action, operation, messageID, previousOperation string, raw json.RawMessage, local chatSentLocal) (map[string]any, error) {
	s, destination, err := a.resolveChatRecipient(ctx, s, binding, action)
	if err != nil {
		return nil, err
	}
	return a.submitResolvedChat(ctx, s, binding, destination, action, operation, messageID, previousOperation, raw, local)
}

func (a *Agent) submitResolvedChat(ctx context.Context, s identity.Session, binding chatBinding, destination *control.Resource, action, operation, messageID, previousOperation string, raw json.RawMessage, local chatSentLocal) (map[string]any, error) {
	sent, err := sentChatIntent(binding.peer, action, raw)
	if err != nil {
		return nil, err
	}
	sent.chatSentLocal = local
	if sent.content.Topic != nil && !offersNamedChatTopics(destination.Capabilities) {
		return nil, errors.New("the paired peer needs a network helper that supports named AC Chat topics")
	}
	if sent.content.Question != "" && !offersFileQuestions(destination.Capabilities) {
		return nil, errors.New("the paired peer needs a network helper that supports separate AC Chat attachment questions")
	}

	target := Target{destination.ID, action, raw}
	if previousOperation != "" {
		if err := a.authorizeChatFileRetry(ctx, s, binding, previousOperation, target); err != nil {
			return nil, err
		}
	}
	result, err := a.submit(ctx, s, Submit{ID: operation, Targets: []Target{target}, chat: &sent, chatRecipient: destination})
	if err != nil {
		return nil, err
	}
	out := map[string]any{"messageId": messageID, "submission": result}
	if attachment := sent.content.Attachment; attachment != nil && sent.content.ExpectReply {
		automaticReply := "inbox-only-size"
		if attachment.Size <= actions.ManagedChatTextLimit || sent.content.Question != "" ||
			(attachment.Name == actions.ChatTextAttachmentName && offersPagedMessages(destination.Capabilities)) {
			automaticReply = "requires-peer-opt-in"
		}
		out["automaticReply"] = automaticReply
	}
	if sent.content.Topic != nil {
		out["topic"] = sent.content.Topic
	}
	return out, nil
}

type chatGrantRefusal struct {
	code, action, peer, message string
	available                   []string
	limit                       *control.LimitUsage
}

func (e *chatGrantRefusal) Error() string { return e.message }

func (e *chatGrantRefusal) fields() map[string]any {
	fields := map[string]any{"code": e.code, "action": e.action, "peer": e.peer, "available": e.available}
	if e.limit != nil {
		fields["expiresAt"], fields["maxUses"], fields["used"] = e.limit.ExpiresAt, e.limit.MaxUses, e.limit.Used
	}
	return fields
}

func matchesChatPeer(resource control.Resource, binding chatBinding) bool {
	return resource.Owner == binding.peer && resource.Handle == binding.peerHandle &&
		resource.Kind == "agent" && strings.HasPrefix(resource.ID, "chat-") && !resource.InboxEnded
}

// The catalog omits actions with no available uses. Its directory still
// includes the offered actions. Consult the grantee's own grant view only
// when an offered action is missing from the available catalog.
func (a *Agent) chatGrantError(ctx context.Context, s identity.Session, binding chatBinding, action string, directory []control.DirectoryResource) error {
	refusal := &chatGrantRefusal{
		code: "peer-not-bound", action: action, peer: binding.peerHandle,
		message: "peer has not bound AC Chat and granted this handle access", available: []string{},
	}
	var mailbox *control.DirectoryResource
	for i := range directory {
		entry := &directory[i]
		if !matchesChatPeer(entry.Resource, binding) {
			continue
		}
		if mailbox != nil {
			return errors.New("peer has more than one AC Chat device inbox")
		}
		mailbox = entry
	}
	if mailbox == nil {
		return refusal
	}
	for _, candidate := range mailbox.GrantedActions {
		if candidate == actions.ChatAction || candidate == actions.ChatFileAction {
			refusal.available = append(refusal.available, candidate)
		}
	}
	if !slices.Contains(mailbox.Actions, action) {
		refusal.code = "peer-not-offering"
		refusal.message = fmt.Sprintf("%s's AC Chat inbox does not offer %s", binding.peerHandle, action)
		return refusal
	}
	var grants struct{ Grants []control.Grant }
	if err := a.remote(ctx, s, "GET", "/v1/grants", nil, &grants); err != nil {
		return err
	}
	refusal.code = "action-not-granted"
	refusal.message = fmt.Sprintf("%s has not granted you AC Chat %s access", binding.peerHandle, action)
	for _, grant := range grants.Grants {
		if grant.Resource != mailbox.ID || grant.Owner != binding.peer || grant.Grantee != s.User {
			continue
		}
		limit, ok := chatActionLimit(grant, action)
		if !ok {
			continue
		}
		switch {
		case !limit.ExpiresAt.After(time.Now()):
			refusal.code = "grant-expired"
			refusal.message = fmt.Sprintf("%s's AC Chat %s grant expired. Ask the peer to renew it", binding.peerHandle, action)
		case limit.Used >= limit.MaxUses:
			refusal.code = "grant-exhausted"
			refusal.message = fmt.Sprintf("%s's AC Chat %s grant is exhausted. Ask the peer to renew it", binding.peerHandle, action)
		default:
			// The grant may have been renewed after the catalog was read.
			return errors.New("AC Chat access changed during the send. Retry with the same message ID")
		}
		refusal.limit = &limit
		return refusal
	}
	return refusal
}

func chatActionLimit(grant control.Grant, action string) (control.LimitUsage, bool) {
	for _, limit := range grant.Limits {
		if limit.Action == action {
			return limit, true
		}
	}
	if len(grant.Limits) == 0 && slices.Contains(grant.Actions, action) {
		return control.LimitUsage{Limit: control.Limit{
			Action: action, ExpiresAt: grant.ExpiresAt, MaxUses: grant.MaxUses,
		}, Used: grant.Used}, true
	}
	return control.LimitUsage{}, false
}

func chatSendTopic(owner, peer, name string, inherited *actions.ChatTopic) (*actions.ChatTopic, error) {
	if inherited != nil || name == "" {
		return inherited, nil
	}
	return actions.NewChatTopic(owner, peer, name)
}

func offersNamedChatTopics(capabilities *control.Capabilities) bool {
	return capabilities != nil && slices.Contains(capabilities.Tools, actions.ChatTopicsCapability)
}

func offersFileQuestions(capabilities *control.Capabilities) bool {
	return capabilities != nil && slices.Contains(capabilities.Tools, actions.ChatFileQuestionCapability)
}

func offersPagedMessages(capabilities *control.Capabilities) bool {
	return capabilities != nil && slices.Contains(capabilities.Tools, actions.ChatPagedMessageCapability)
}

func inlineChatReplyID(resource, replyID string) string {
	return key(resource + "\x00" + replyID)
}

// The incoming inbox item identifies the parent, while a caller-supplied
// reply ID identifies one child. Both inline and file routes use that child.
func explicitChatReplyID(binding chatBinding, parent, replyID string) string {
	return key(binding.resource + "\x00" + binding.peer + "\x00manual-reply\x00" + parent + "\x00" + replyID)
}

func implicitChatFileReplyID(resource, parent string) string {
	return key(resource + "\x00reply-file\x00" + parent)
}

func (a *Agent) sendChatFilePart(ctx context.Context, s identity.Session, binding chatBinding, in chatInput, destination *control.Resource) (map[string]any, error) {
	if in.ReplyID != "" && (!idPattern.MatchString(in.ReplyID) || in.ReplyTo == "") {
		return nil, actions.ErrInvalid
	}
	if in.To != binding.peerHandle || !idPattern.MatchString(in.ID) || in.File == nil || in.Attempt < 0 {
		return nil, actions.ErrInvalid
	}
	part := *in.File
	part.ReplyTo = ""
	part.MessageID = key(binding.resource + "\x00" + binding.peer + "\x00file\x00" + in.ID)
	if in.ReplyTo != "" {
		if in.Topic != "" {
			return nil, errors.New("an attachment reply inherits its parent topic")
		}
		parent, err := actions.FindChatNote(ctx, a.localConfig(s), binding.resource, binding.peer, in.ReplyTo)
		if err != nil {
			return nil, err
		}
		part.ReplyTo = parent.MessageID
		in.inheritedTopic = parent.Topic
		part.MessageID = implicitChatFileReplyID(binding.resource, in.ReplyTo)
		if in.ReplyID != "" {
			part.MessageID = explicitChatReplyID(binding, in.ReplyTo, in.ReplyID)
		}
		if in.managedFileReplyID != "" {
			part.MessageID = in.managedFileReplyID
		}
	}
	topic, err := chatSendTopic(s.User, binding.peer, in.Topic, in.inheritedTopic)
	if err != nil {
		return nil, err
	}
	part.Topic = topic
	if !part.Valid() {
		return nil, actions.ErrInvalid
	}
	raw, err := json.Marshal(part)
	if err != nil {
		return nil, err
	}
	operation := chatFileOperation(part.MessageID, part.Index, in.Attempt)
	var previous string
	if in.Attempt > 0 {
		previous = chatFileOperation(part.MessageID, part.Index, in.Attempt-1)
	}
	var local chatSentLocal
	if in.managedFileReply {
		local.managedReply = part.Data
	} else {
		local.upload = &chatUpload{ID: in.ID, ReplyTo: in.ReplyTo, ReplyID: in.ReplyID, Topic: in.Topic}
	}
	if destination == nil {
		return a.submitChatPayload(ctx, s, binding, actions.ChatFileAction, operation, part.MessageID, previous, raw, local)
	}
	return a.submitResolvedChat(ctx, s, binding, destination, actions.ChatFileAction, operation, part.MessageID, previous, raw, local)
}

type chatPartOutcome struct {
	Data  map[string]any `json:"data,omitempty"`
	Error string         `json:"error,omitempty"`
}

func (a *Agent) sendChatFileWindow(ctx context.Context, s identity.Session, binding chatBinding, in chatInput) ([]chatPartOutcome, error) {
	if in.To != binding.peerHandle || in.Attempt != 0 || in.File != nil ||
		len(in.Files) < 2 || len(in.Files) > maxChatFileWindow {
		return nil, actions.ErrInvalid
	}
	first := in.Files[0]
	for i, part := range in.Files {
		if part.Index < 0 || part.ChatAttachment != first.ChatAttachment || part.ExpectReply != first.ExpectReply || part.Question != first.Question ||
			(i > 0 && (part.Index == 0 || part.Index-1 != in.Files[i-1].Index)) {
			return nil, actions.ErrInvalid
		}
	}
	s, destination, err := a.resolveChatRecipient(ctx, s, binding, actions.ChatFileAction)
	if err != nil {
		return nil, err
	}
	results := make([]chatPartOutcome, len(in.Files))
	var uploads sync.WaitGroup
	for i := range in.Files {
		uploads.Go(func() {
			item := in
			item.File = &in.Files[i]
			out, err := a.sendChatFilePart(ctx, s, binding, item, destination)
			if err != nil {
				results[i].Error = err.Error()
			} else {
				results[i].Data = out
			}
		})
	}
	uploads.Wait()
	return results, nil
}

func (a *Agent) chatOperation(ctx context.Context, s identity.Session, binding chatBinding, operation string, in chatInput) (any, error) {
	switch operation {
	case "send":
		if in.ReplyID != "" {
			return nil, actions.ErrInvalid
		}
		if in.ExpectReply {
			return a.sendChatQuestion(ctx, s, binding, in)
		}
		return a.sendChat(ctx, s, binding, in, "")
	case "file-part":
		return a.sendChatFilePart(ctx, s, binding, in, nil)
	case "file-parts":
		return a.sendChatFileWindow(ctx, s, binding, in)
	case "queue-file":
		return a.queueChatUpload(ctx, s, binding, in)
	case "upload-status", "cancel-upload":
		return a.inspectChatUpload(ctx, s, binding, in.ID, operation == "cancel-upload")
	case "message-status":
		return a.chatMessageStatus(ctx, s, binding, in.MessageID)
	case "file-status":
		return a.chatFileStatus(ctx, s, binding, in)
	case "read-file":
		return actions.ReadChatFile(ctx, a.localConfig(s), binding.resource, binding.peer, in.MessageID, in.Offset)
	case "export-file":
		return actions.ExportChatFile(ctx, a.localConfig(s), binding.resource, binding.peer, in.MessageID,
			in.SavePath, in.ExpectedSHA256, in.BatchBytes)
	case "sent":
		return a.chatSentHistory(ctx, s, binding, in.Before, in.Limit)
	case "history":
		page, err := actions.ChatHistory(ctx, a.localConfig(s), binding.resource, binding.peer, in.Before, in.Limit)
		if err != nil {
			return nil, err
		}
		if _, err := a.activeChat(s, binding.token); err != nil {
			return nil, err
		}
		return struct {
			actions.ChatHistoryResult
			From string `json:"from"`
		}{page, binding.peerHandle}, nil
	case "wait":
		result, err := actions.ChatInbox(ctx, a.localConfig(s), binding.resource, binding.peer, in.After, in.ReplyTo, in.WaitSeconds)
		if err != nil {
			return nil, err
		}
		if _, err := a.activeChat(s, binding.token); err != nil {
			return nil, err
		}
		type note struct {
			actions.ChatNote
			From string `json:"from"`
		}
		notes := make([]note, 0, len(result.Messages))
		for _, message := range result.Messages {
			notes = append(notes, note{ChatNote: message, From: binding.peerHandle})
		}
		return map[string]any{"messages": notes, "truncated": result.Truncated}, nil
	case "reply":
		if in.ReplyID != "" && !idPattern.MatchString(in.ReplyID) {
			return nil, actions.ErrInvalid
		}
		if in.Topic != "" {
			return nil, errors.New("a reply inherits its parent topic")
		}
		parent, err := actions.FindChatNote(ctx, a.localConfig(s), binding.resource, binding.peer, in.MessageID)
		if err != nil {
			return nil, err
		}
		in.To = binding.peerHandle
		in.ID = "reply-" + in.MessageID
		in.inheritedTopic = parent.Topic
		return a.sendChat(ctx, s, binding, in, parent.MessageID)
	default:
		return nil, errors.New("unknown AC Chat operation")
	}
}

func chatFileOperation(messageID string, index int64, attempt int) string {
	original := messageID + "\x00" + strconv.FormatInt(index, 10)
	if attempt == 0 {
		return key(original)
	}
	return key(original + "\x00" + strconv.Itoa(attempt))
}

func (a *Agent) authorizeChatFileRetry(ctx context.Context, s identity.Session, binding chatBinding, previousOperation string, target Target) error {
	path := filepath.Join(a.cfg.Dir, key(s.User), "submissions", key(previousOperation)+".json")
	record, err := readSendRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("The previous AC Chat file attempt was not submitted")
	}
	if err != nil {
		return err
	}
	intent, err := json.Marshal(Submit{ID: previousOperation, Targets: []Target{target}})
	if err != nil {
		return err
	}
	if record.Digest != key(string(intent)) {
		return errors.New("An AC Chat file retry must use the original bytes and recipient")
	}
	row, err := a.chatDelivery(ctx, s, binding, previousOperation, actions.ChatFileAction)
	if err != nil {
		return err
	}
	status, _ := row["status"].(string)
	if !retryableChatFile(status) {
		return errors.New("Only expired or uncertain AC Chat file parts can be resubmitted")
	}
	return nil
}

func retryableChatFile(status string) bool {
	return status == "expired" || status == "uncertain"
}

func (a *Agent) chatDelivery(ctx context.Context, s identity.Session, binding chatBinding, operation, action string) (map[string]any, error) {
	result, err := a.receipt(ctx, s, operation)
	if errors.Is(err, errUnknownSubmission) {
		return map[string]any{"status": "unsubmitted"}, nil
	}
	if err != nil {
		var refusal statusError
		// A submission may have been journaled locally without reaching the
		// relay. Its sealed deadline still prevents that attempt from delivering.
		if errors.As(err, &refusal) && refusal.code == http.StatusNotFound {
			path := filepath.Join(a.cfg.Dir, key(s.User), "submissions", key(operation)+".json")
			record, readErr := readSendRecord(path)
			if readErr == nil && len(record.Wire.Children) == 1 {
				child := record.Wire.Children[0]
				a.mu.Lock()
				peer := a.policy.Pins[child.Device]
				a.mu.Unlock()
				if child.Action == action && peer.User == binding.peer {
					status := "unconfirmed"
					if !child.ExpiresAt.After(time.Now()) {
						status = "expired"
					}
					return map[string]any{"status": status}, nil
				}
			}
		}
		return nil, err
	}
	rows := allRows(result)
	if len(rows) != 1 || rows[0]["action"] != action || rows[0]["peer"] != binding.peer {
		return nil, actions.ErrDenied
	}
	return rows[0], nil
}

func (a *Agent) chatMessageStatus(ctx context.Context, s identity.Session, binding chatBinding, messageID string) (any, error) {
	if !chatMessageID(messageID) {
		return nil, actions.ErrInvalid
	}
	row, err := a.chatDelivery(ctx, s, binding, messageID, actions.ChatAction)
	if err != nil {
		return nil, err
	}
	if _, err := a.activeChat(s, binding.token); err != nil {
		return nil, err
	}
	status, _ := row["status"].(string)
	result := map[string]any{"messageId": messageID, "status": status, "deliveryVerified": false}
	if status != "completed" {
		return result, nil
	}
	proof, _ := row["result"].(map[string]any)
	child, _ := row["id"].(string)
	// The recipient's signed mailbox result uses the recipient's action
	// receipt ID, derived from the original sender and relay child ID.
	if child == "" || proof["status"] != "completed" || proof["messageId"] != key(s.User+"\x00"+child) {
		result["status"] = "unverified"
		return result, nil
	}
	var actualTopic *actions.ChatTopic
	if rawTopic := proof["topic"]; rawTopic != nil {
		raw, err := json.Marshal(rawTopic)
		if err != nil || json.Unmarshal(raw, &actualTopic) != nil || actualTopic == nil {
			result["status"] = "unverified"
			return result, nil
		}
	}
	topic, valid := a.verifyChatTopic(s, binding.peer, messageID, actualTopic)
	if !valid {
		result["status"] = "unverified"
		return result, nil
	}
	result["deliveryVerified"] = true
	result["inboxId"] = proof["messageId"]
	if topic != nil {
		result["topic"] = topic
	}
	return result, nil
}

func (a *Agent) verifyChatTopic(s identity.Session, peer, messageID string, actual *actions.ChatTopic) (*actions.ChatTopic, bool) {
	record, err := readChatSent(filepath.Join(a.chatSentDir(s, peer), "items", messageID+".json"))
	if errors.Is(err, os.ErrNotExist) && actual == nil {
		return nil, true // Sent copies were introduced after signed receipts.
	}
	if err != nil || record.MessageID != messageID {
		return nil, false
	}
	return actual, actions.SameChatTopic(record.Topic, actual)
}

type chatFilePartStatus struct {
	QuestionSHA256 string                  `json:"questionSha256,omitempty"`
	Index          int64                   `json:"index"`
	Status         string                  `json:"status"`
	Retryable      bool                    `json:"retryable,omitempty"`
	Attachment     *actions.ChatAttachment `json:"attachment,omitempty"`
	Topic          *actions.ChatTopic      `json:"topic,omitempty"`
}

func (a *Agent) chatFilePartStatus(ctx context.Context, s identity.Session, binding chatBinding, messageID string, index int64, attempt int) (chatFilePartStatus, error) {
	part := chatFilePartStatus{Index: index}
	row, err := a.chatDelivery(ctx, s, binding, chatFileOperation(messageID, index, attempt), actions.ChatFileAction)
	if err != nil {
		return part, err
	}
	part.Status, _ = row["status"].(string)
	part.Retryable = retryableChatFile(part.Status)
	if part.Status == "completed" {
		value, _ := json.Marshal(row["result"])
		var proof struct {
			QuestionSHA256 string
			MessageID      string
			Attachment     *actions.ChatAttachment
			Topic          *actions.ChatTopic
		}
		if json.Unmarshal(value, &proof) != nil || proof.MessageID != messageID {
			part.Status = "unverified"
		} else if proof.Attachment != nil {
			topic, valid := a.verifyChatTopic(s, binding.peer, messageID, proof.Topic)
			if !valid || !a.verifyFileQuestionReceipt(s, binding.peer, messageID, proof.QuestionSHA256) {
				part.Status = "unverified"
			} else {
				part.Attachment, part.Topic, part.QuestionSHA256 = proof.Attachment, topic, proof.QuestionSHA256
			}
		}
	}
	return part, nil
}

func (a *Agent) verifyFileQuestionReceipt(s identity.Session, peer, messageID, digest string) bool {
	record, err := readChatSent(filepath.Join(a.chatSentDir(s, peer), "items", messageID+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return digest == "" // Old receipts can predate the local sent journal.
	}
	if err != nil || record.MessageID != messageID {
		return false
	}
	if record.Question == "" {
		return digest == ""
	}
	return digest == key(record.Question)
}

func (a *Agent) chatFileStatus(ctx context.Context, s identity.Session, binding chatBinding, in chatInput) (any, error) {
	messageID, decodeErr := hex.DecodeString(in.MessageID)
	const maxPage = 32
	if decodeErr != nil || len(messageID) != 32 || in.FromPart < 0 || in.FromPart > math.MaxInt64-maxPage ||
		in.PartCount < 1 || in.PartCount > maxPage || in.Attempt < 0 {
		return nil, actions.ErrInvalid
	}
	parts := make([]chatFilePartStatus, in.PartCount)
	errs := make([]error, in.PartCount)
	workers := min(4, in.PartCount)
	var readers sync.WaitGroup
	for start := range workers {
		readers.Go(func() {
			for offset := start; offset < len(parts); offset += workers {
				parts[offset], errs[offset] = a.chatFilePartStatus(ctx, s, binding,
					in.MessageID, in.FromPart+int64(offset), in.Attempt)
				if errs[offset] != nil {
					return
				}
			}
		})
	}
	readers.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	if _, err := a.activeChat(s, binding.token); err != nil {
		return nil, err
	}
	return map[string]any{"messageId": in.MessageID, "parts": parts, "attempt": in.Attempt, "nextPart": in.FromPart + int64(in.PartCount)}, nil
}

func (a *Agent) serveChat(w http.ResponseWriter, r *http.Request) {
	operation := r.PathValue("verb")
	limit := int64(64 << 10)
	if operation == "file-parts" {
		limit *= maxChatFileWindow
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	var in chatInput
	if err := body(r, &in); err != nil {
		reply(w, nil, err)
		return
	}
	s, err := a.getSession(r.Context())
	if err != nil {
		reply(w, nil, err)
		return
	}
	switch operation {
	case "bind":
		out, err := a.bindChat(r.Context(), s, in)
		reply(w, out, err)
		return
	case "bind-managed":
		out, err := a.bindManagedChat(r.Context(), s, in)
		reply(w, out, err)
		return
	case "connect-managed":
		var out any
		var err error
		if in.Peer != "" {
			out, err = a.connectAutomaticFriendChat(r.Context(), s, in.As, in.Peer)
		} else {
			out, err = a.connectManagedChat(r.Context(), s, in.As)
		}
		reply(w, out, err)
		return
	case "inbox-managed":
		out, err := a.managedChatInbox(r.Context(), s, in.As, in.After)
		reply(w, out, err)
		return
	case "unbind-managed":
		reply(w, nil, a.unbindManagedChat(r.Context(), s, in.As))
		return
	}
	header := r.Header.Values("Authorization")
	if len(header) != 1 || !strings.HasPrefix(header[0], "Bearer ") {
		reply(w, nil, errChatBinding)
		return
	}
	binding, err := a.activeChat(s, strings.TrimPrefix(header[0], "Bearer "))
	if err != nil {
		reply(w, nil, err)
		return
	}
	out, err := a.chatOperation(r.Context(), s, binding, operation, in)
	reply(w, out, err)
}
