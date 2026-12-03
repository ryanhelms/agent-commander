package device

import (
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/identity"
)

const chatUploadPartBytes = 32 << 10
const chatUploadHashBytes = 8 << 20

type chatUploadSource struct {
	Device   uint64
	Inode    uint64
	Size     int64
	Modified time.Time
}

type chatUploadSpec struct {
	Question                                      string `json:",omitempty"`
	Path, ExpectedSHA256, Topic, ReplyTo, ReplyID string
	ExpectReply                                   bool
}

type chatUploadProgress struct {
	ID               string                 `json:"id"`
	MessageID        string                 `json:"messageId,omitempty"`
	Status           string                 `json:"status"`
	Attachment       actions.ChatAttachment `json:"attachment"`
	HashedBytes      int64                  `json:"hashedBytes"`
	NextPart         int64                  `json:"nextPart"`
	Parts            int64                  `json:"parts"`
	Error            string                 `json:"error,omitempty"`
	DeliveryVerified *bool                  `json:"deliveryVerified,omitempty"`
}

type chatUploadJob struct {
	chatUploadProgress
	Spec           chatUploadSpec
	Source         chatUploadSource
	HashState      []byte
	NextAttempt    time.Time
	PeekedLast     bool
	ReceiptPart    int64
	ReceiptAttempt int
	RepairPending  bool
}

func uploadSource(path string) (*os.File, chatUploadSource, error) {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, chatUploadSource{}, err
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, chatUploadSource{}, err
	}
	source, err := uploadFileStamp(file)
	if err != nil {
		file.Close()
		return nil, chatUploadSource{}, err
	}
	return file, source, nil
}

func uploadFileStamp(file *os.File) (chatUploadSource, error) {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return chatUploadSource{}, errors.New("an AC Chat upload needs a regular source file")
	}
	stat := info.Sys().(*syscall.Stat_t)
	return chatUploadSource{Device: uint64(stat.Dev), Inode: uint64(stat.Ino), Size: info.Size(), Modified: info.ModTime().UTC()}, nil
}

// Enrollment, enrolled device and peer all fence jobs. Reconnecting an MCP
// client does not change the enrollment. Replacing it does.
func (a *Agent) chatUploadScope(s identity.Session, binding chatBinding) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.policy.ManagedChat
	prefix := ""
	if binding.friendMode {
		peer, ok := a.policy.FriendChatPeers[binding.peer]
		if !ok || a.automaticFriendChatClient == "" || a.friendChatAppliedFor != s.User {
			return "", false
		}
		r, prefix = &peer, "friends|"
	}
	if r == nil || a.creds.Session.User != s.User || a.creds.Session.Device != s.Device ||
		r.Device != s.Device || r.Resource != binding.resource || r.Peer != binding.peer ||
		!r.ExpiresAt.After(time.Now()) {
		return "", false
	}
	path := filepath.Join(a.chatSentDir(s, r.Peer), "uploads", key(prefix+r.Resource+"|"+r.StartsAt.UTC().Format(time.RFC3339Nano)))
	return path, true
}

func readChatUpload(path string) (chatUploadJob, error) {
	var job chatUploadJob
	raw, err := os.ReadFile(path)
	if err != nil {
		return job, err
	}
	if json.Unmarshal(raw, &job) != nil || !idPattern.MatchString(job.ID) ||
		!filepath.IsAbs(job.Spec.Path) || job.Attachment.Size < 0 || job.Source.Size != job.Attachment.Size ||
		job.Parts < 1 || job.Parts != (job.Attachment.Size-1)/chatUploadPartBytes+1 ||
		job.HashedBytes < 0 || job.HashedBytes > job.Attachment.Size || job.NextPart < 0 || job.NextPart > job.Parts ||
		job.ReceiptPart < 0 || job.ReceiptPart > job.Parts || job.ReceiptAttempt < 0 {
		return chatUploadJob{}, actions.ErrUnavailable
	}
	return job, nil
}

func chatUploadPaths(scope, id string) (pending, finished string) {
	name := key(id) + ".json"
	return filepath.Join(scope, "pending", name), filepath.Join(scope, "finished", name)
}

func (a *Agent) queueChatUpload(ctx context.Context, s identity.Session, binding chatBinding, in chatInput) (chatUploadProgress, error) {
	scope, ok := a.chatUploadScope(s, binding)
	if !ok {
		return chatUploadProgress{}, errors.New("background uploads need an enrolled AC Chat mailbox")
	}
	if in.To != binding.peerHandle || !idPattern.MatchString(in.ID) || !filepath.IsAbs(in.UploadPath) ||
		(in.ExpectedSHA256 != "" && !chatMessageID(in.ExpectedSHA256)) ||
		(in.ReplyID != "" && (!idPattern.MatchString(in.ReplyID) || in.ReplyTo == "")) {
		return chatUploadProgress{}, actions.ErrInvalid
	}
	if in.ReplyTo != "" {
		if in.Topic != "" {
			return chatUploadProgress{}, errors.New("an attachment reply inherits its parent topic")
		}
		if _, err := actions.FindChatNote(ctx, a.localConfig(s), binding.resource, binding.peer, in.ReplyTo); err != nil {
			return chatUploadProgress{}, err
		}
	}
	if _, err := chatSendTopic(s.User, binding.peer, in.Topic, nil); err != nil {
		return chatUploadProgress{}, err
	}
	spec := chatUploadSpec{Path: filepath.Clean(in.UploadPath), ExpectedSHA256: in.ExpectedSHA256, Topic: in.Topic,
		ReplyTo: in.ReplyTo, ReplyID: in.ReplyID, ExpectReply: in.ExpectReply, Question: in.Question}
	name := in.UploadName
	if name == "" {
		name = filepath.Base(spec.Path)
	}
	// Validate metadata before persisting. The same validator runs for real parts.
	empty := actions.ChatFilePart{ChatAttachment: actions.ChatAttachment{Name: name, SHA256: key("")}, MessageID: key(in.ID),
		ExpectReply: spec.ExpectReply, Question: spec.Question}
	if !empty.Valid() {
		return chatUploadProgress{}, actions.ErrInvalid
	}
	pending, finished := chatUploadPaths(scope, in.ID)
	unlock, err := a.lockSubmission(ctx, pending)
	if err != nil {
		return chatUploadProgress{}, err
	}
	defer unlock()
	for _, path := range []string{finished, pending} {
		if prior, err := readChatUpload(path); err == nil {
			if prior.Spec != spec || prior.Attachment.Name != name {
				return chatUploadProgress{}, actions.ErrConflict
			}
			return prior.chatUploadProgress, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return chatUploadProgress{}, err
		}
	}
	if spec.Question != "" {
		_, peer, err := a.resolveChatRecipient(ctx, s, binding, actions.ChatFileAction)
		if err != nil {
			return chatUploadProgress{}, err
		}
		if !offersFileQuestions(peer.Capabilities) {
			return chatUploadProgress{}, errors.New("the paired peer needs a network helper that supports separate AC Chat attachment questions")
		}
	}

	file, source, err := uploadSource(spec.Path)
	if err != nil {
		return chatUploadProgress{}, errors.New("the AC Chat upload could not open its source file")
	}
	file.Close()
	for _, dir := range []string{filepath.Dir(pending), filepath.Dir(finished)} {
		if err := privateDir(dir); err != nil {
			return chatUploadProgress{}, err
		}
	}
	job := chatUploadJob{Spec: spec, Source: source, chatUploadProgress: chatUploadProgress{
		ID: in.ID, Status: "queued", Attachment: actions.ChatAttachment{Name: name, Size: source.Size},
		Parts: (source.Size-1)/chatUploadPartBytes + 1, DeliveryVerified: new(bool),
	}}
	if err := save(pending, job); err != nil {
		return chatUploadProgress{}, err
	}
	return job.chatUploadProgress, nil
}

func (a *Agent) inspectChatUpload(ctx context.Context, s identity.Session, binding chatBinding, id string, cancel bool) (chatUploadProgress, error) {
	scope, ok := a.chatUploadScope(s, binding)
	if !ok || !idPattern.MatchString(id) {
		return chatUploadProgress{}, actions.ErrDenied
	}
	pending, finished := chatUploadPaths(scope, id)
	if cancel {
		unlock, err := a.lockSubmission(ctx, pending)
		if err != nil {
			return chatUploadProgress{}, err
		}
		defer unlock()
	}
	job, err := readChatUpload(finished)
	if errors.Is(err, os.ErrNotExist) {
		job, err = readChatUpload(pending)
		if err == nil && cancel {
			job.Status, job.Error = "cancelled", ""
			err = finishChatUpload(pending, finished, job)
		} else if errors.Is(err, os.ErrNotExist) {
			// Completion may have moved the job between the two reads.
			job, err = readChatUpload(finished)
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		err = errors.New("no AC Chat upload with that ID in this mailbox")
	}
	return job.chatUploadProgress, err
}

// Write the terminal record first. If a crash leaves the pending copy, the
// worker retires it before sending another part.
func finishChatUpload(pending, finished string, job chatUploadJob) error {
	job.HashState = nil
	if err := save(finished, job); err != nil {
		return err
	}
	return os.Remove(pending)
}

func (a *Agent) syncChatUploads(ctx context.Context, who identity.Session) {
	for ctx.Err() == nil {
		s, err := a.getSession(ctx)
		if err != nil || s.User != who.User || s.Device != who.Device {
			return
		}
		if !a.advanceChatUploads(ctx, s) && !wait(ctx, 500*time.Millisecond) {
			return
		}
	}
}

func (a *Agent) advanceChatUploads(ctx context.Context, s identity.Session) bool {
	a.mu.Lock()
	var bindings []chatBinding
	if r := a.policy.ManagedChat; r != nil {
		bindings = append(bindings, chatBinding{user: s.User, device: s.Device, resource: r.Resource, handle: r.Handle,
			peer: r.Peer, peerHandle: r.PeerHandle, expires: r.ExpiresAt, pairingID: r.PairingID})
	}
	if a.automaticFriendChatClient != "" && a.friendChatAppliedFor == s.User {
		for _, r := range a.policy.FriendChatPeers {
			bindings = append(bindings, chatBinding{user: s.User, device: s.Device, resource: r.Resource,
				peer: r.Peer, peerHandle: r.PeerHandle, expires: r.ExpiresAt, friendMode: true})
		}
	}
	a.mu.Unlock()
	progress := false
	for _, binding := range bindings {
		if a.advanceBoundChatUploads(ctx, s, binding) {
			progress = true
		}
	}
	return progress
}

func (a *Agent) advanceBoundChatUploads(ctx context.Context, s identity.Session, binding chatBinding) bool {
	scope, ok := a.chatUploadScope(s, binding)
	if !ok {
		return false
	}
	dir := filepath.Join(scope, "pending")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	progress := false
	for _, entry := range entries {
		if ctx.Err() != nil {
			break
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		pending := filepath.Join(dir, entry.Name())
		finished := filepath.Join(scope, "finished", entry.Name())
		if a.advanceChatUpload(ctx, s, binding, scope, pending, finished) {
			progress = true
		}
	}
	return progress
}

func (a *Agent) advanceChatUpload(ctx context.Context, s identity.Session, binding chatBinding, scope, pending, finished string) bool {
	unlock, err := a.lockSubmission(ctx, pending)
	if err != nil {
		return false
	}
	defer unlock()
	if _, err := readChatUpload(finished); err == nil {
		_ = os.Remove(pending)
		return false
	} else if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	job, err := readChatUpload(pending)
	if err != nil || job.NextAttempt.After(time.Now()) {
		return false
	}
	if job.DeliveryVerified == nil {
		job.DeliveryVerified = new(bool)
	}
	if job.NextPart == job.Parts {
		return a.reconcileChatUpload(ctx, s, binding, scope, pending, finished, job)
	}
	file, stamp, err := uploadSource(job.Spec.Path)
	if err != nil || stamp != job.Source {
		if file != nil {
			file.Close()
		}
		job.Status, job.Error = "source-changed", "The original source file is unavailable or has changed."
		_ = finishChatUpload(pending, finished, job)
		return false
	}
	defer file.Close()
	if job.Attachment.SHA256 == "" {
		if err := job.hashSource(ctx, file); err != nil {
			if ctx.Err() == nil {
				job.Status, job.Error = "source-changed", err.Error()
				_ = finishChatUpload(pending, finished, job)
			}
			return false
		}
		return ctx.Err() == nil && save(pending, job) == nil
	}
	a.managedChatMu.Lock()
	if now, ok := a.chatUploadScope(s, binding); !ok || now != scope || ctx.Err() != nil {
		a.managedChatMu.Unlock()
		return false
	}
	// Keep a stalled upload from holding the same mailbox lock as managed
	// replies and enrollment changes for a full remote HTTP timeout.
	window, cancel := context.WithTimeout(ctx, 8*time.Second)
	err = a.submitChatUploadWindow(window, s, binding, file, &job)
	cancel()
	a.managedChatMu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		if errors.Is(err, errChatUploadSourceChanged) {
			job.Status, job.Error = "source-changed", err.Error()
			_ = finishChatUpload(pending, finished, job)
			return false
		}
		job.Status, job.Error, job.NextAttempt = "waiting", err.Error(), time.Now().Add(3*time.Second)
		_ = save(pending, job)
		return false
	}
	job.Status, job.Error, job.NextAttempt = "uploading", "", time.Time{}
	if job.NextPart == job.Parts {
		job.Status, job.NextAttempt = "submitted", time.Now().Add(time.Second)
	}
	return save(pending, job) == nil
}

// The completing part signs publication. Most transfers publish on the last
// part, but a later-delivered earlier part can publish an out-of-order file.
// After a quick last-part check, walk receipts without racing past a gap.
func (a *Agent) reconcileChatUpload(ctx context.Context, s identity.Session, binding chatBinding, scope, pending, finished string, job chatUploadJob) bool {
	finish := func(status, message string) bool {
		job.Status, job.Error = status, message
		return finishChatUpload(pending, finished, job) == nil
	}
	pause := func(message string) bool {
		job.Error, job.NextAttempt = message, time.Now().Add(3*time.Second)
		_ = save(pending, job)
		return false
	}
	if job.ReceiptPart >= job.Parts || !chatMessageID(job.MessageID) {
		return finish("verification-failed", "The helper could not verify Inbox publication from the file receipts.")
	}
	probe, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	index, attempt := job.ReceiptPart, job.ReceiptAttempt
	if !job.PeekedLast {
		index, attempt = job.Parts-1, 0
	}
	part, err := a.chatFilePartStatus(probe, s, binding, job.MessageID, index, attempt)
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		return pause(err.Error())
	}
	if job.RepairPending {
		if part.Status == "unsubmitted" || part.Status == "unconfirmed" {
			err := a.retryChatUploadPart(probe, s, binding, scope, job)
			if ctx.Err() != nil {
				return false
			}
			if errors.Is(err, errChatUploadSourceChanged) && part.Status == "unsubmitted" {
				return finish("source-changed", err.Error())
			}
			if err != nil {
				return pause(err.Error())
			}
			job.RepairPending, job.Error, job.NextAttempt = false, "", time.Time{}
			return save(pending, job) == nil
		}
		// A previous worker may have posted this repair and exited before
		// saving its cursor. Observe the recorded submission first so an
		// admitted replacement does not require the source a second time.
		job.RepairPending = false
	}
	if part.Attachment != nil {
		if *part.Attachment != job.Attachment {
			return finish("verification-failed", "The signed Inbox receipt describes a different attachment.")
		}
		*job.DeliveryVerified = true
		return finish("submitted", "")
	}
	job.Error, job.NextAttempt = "", time.Time{}
	if !job.PeekedLast {
		job.PeekedLast = true
		return save(pending, job) == nil
	}
	switch {
	case part.Retryable:
		// Persist the new attempt before submitting it. A restart may
		// resend only that same attempt if its acknowledgement was lost.
		job.ReceiptAttempt++
		job.RepairPending = true
		return save(pending, job) == nil
	case part.Status == "completed":
		job.ReceiptPart++
		job.ReceiptAttempt = 0
		return save(pending, job) == nil
	case part.Status == "pending" || part.Status == "processing" || part.Status == "unconfirmed":
		return pause("")
	default:
		return finish("verification-failed", "A file part ended with status "+part.Status+".")
	}
}

func (a *Agent) retryChatUploadPart(ctx context.Context, s identity.Session, binding chatBinding, scope string, job chatUploadJob) error {
	file, stamp, err := uploadSource(job.Spec.Path)
	if err != nil {
		return errChatUploadSourceChanged
	}
	defer file.Close()
	if stamp != job.Source {
		return errChatUploadSourceChanged
	}
	in, err := job.readParts(binding, file, job.ReceiptPart, job.ReceiptPart+1)
	if err != nil {
		return err
	}
	in.File, in.Files, in.Attempt = &in.Files[0], nil, job.ReceiptAttempt
	a.managedChatMu.Lock()
	defer a.managedChatMu.Unlock()
	if now, ok := a.chatUploadScope(s, binding); !ok || now != scope {
		return actions.ErrDenied
	}
	_, err = a.sendChatFilePart(ctx, s, binding, in, nil)
	return err
}

var errChatUploadSourceChanged = errors.New("The original source file is unavailable or has changed.")

func (job *chatUploadJob) hashSource(ctx context.Context, file *os.File) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	digest := sha256.New()
	if job.HashedBytes != 0 {
		if err := digest.(encoding.BinaryUnmarshaler).UnmarshalBinary(job.HashState); err != nil {
			return errChatUploadSourceChanged
		}
	}
	count := min(int64(chatUploadHashBytes), job.Source.Size-job.HashedBytes)
	if _, err := io.CopyN(digest, io.NewSectionReader(file, job.HashedBytes, count), count); err != nil {
		return errChatUploadSourceChanged
	}
	stamp, err := uploadFileStamp(file)
	if err != nil || stamp != job.Source {
		return errChatUploadSourceChanged
	}
	job.HashedBytes += count
	if job.HashedBytes == job.Source.Size {
		digestHex := hex.EncodeToString(digest.Sum(nil))
		if job.Spec.ExpectedSHA256 != "" && digestHex != job.Spec.ExpectedSHA256 {
			return errChatUploadSourceChanged
		}
		job.Attachment.SHA256, job.HashState, job.Status = digestHex, nil, "uploading"
		return nil
	}
	job.Status = "hashing"
	job.HashState, err = digest.(encoding.BinaryMarshaler).MarshalBinary()
	return err
}

func (a *Agent) submitChatUploadWindow(ctx context.Context, s identity.Session, binding chatBinding, file *os.File, job *chatUploadJob) error {
	end := min(job.NextPart+maxChatFileWindow, job.Parts-1)
	if job.NextPart == job.Parts-1 {
		end++
	}
	in, err := job.readParts(binding, file, job.NextPart, end)
	if err != nil {
		return err
	}
	if len(in.Files) == 1 {
		in.File, in.Files = &in.Files[0], nil
		out, err := a.sendChatFilePart(ctx, s, binding, in, nil)
		if err != nil {
			return err
		}
		job.MessageID, _ = out["messageId"].(string)
		job.NextPart++
		return nil
	}
	results, err := a.sendChatFileWindow(ctx, s, binding, in)
	if err != nil {
		return err
	}
	for _, result := range results {
		if result.Error != "" {
			return errors.New(result.Error)
		}
		job.MessageID, _ = result.Data["messageId"].(string)
		job.NextPart++
	}
	return nil
}

func (job *chatUploadJob) readParts(binding chatBinding, file *os.File, first, end int64) (chatInput, error) {
	in := chatInput{To: binding.peerHandle, ID: job.ID, Topic: job.Spec.Topic, ReplyTo: job.Spec.ReplyTo, ReplyID: job.Spec.ReplyID}
	for index := first; index < end; index++ {
		offset := index * chatUploadPartBytes
		data := make([]byte, min(int64(chatUploadPartBytes), job.Source.Size-offset))
		if _, err := file.ReadAt(data, offset); err != nil {
			return chatInput{}, errChatUploadSourceChanged
		}
		in.Files = append(in.Files, actions.ChatFilePart{ChatAttachment: job.Attachment, Index: index, Data: data, ExpectReply: job.Spec.ExpectReply, Question: job.Spec.Question})
	}
	stamp, err := uploadFileStamp(file)
	if err != nil || stamp != job.Source {
		return chatInput{}, errChatUploadSourceChanged
	}
	return in, nil
}
