package device

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/testpilot"
)

func TestACChatBackgroundUploadSurvivesSenderRestart(t *testing.T) {
	pilot := testpilot.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	alice := startPeer(t, ctx, pilot, 0, "alice", nil)
	bob := startPeer(t, ctx, pilot, 1, "bob", nil)
	for _, who := range []*pilotPeer{alice, bob} {
		who.must(t, ctx, "/tray/login", input{Handle: who.handle}, nil)
		who.waitOnline(t, ctx)
	}
	alice.must(t, ctx, "/tray/request", input{Handle: bob.handle}, nil)
	bob.must(t, ctx, "/tray/accept", input{Handle: alice.handle}, nil)

	call := func(who *pilotPeer, verb, token string, in chatInput, result any) {
		t.Helper()
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, "/chat/"+verb, bytes.NewReader(raw)).WithContext(ctx)
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		who.api.ServeHTTP(response, request)
		var envelope struct {
			OK    bool
			Data  json.RawMessage
			Error string
		}
		if json.Unmarshal(response.Body.Bytes(), &envelope) != nil || !envelope.OK || json.Unmarshal(envelope.Data, result) != nil {
			t.Fatalf("%s %s: %s", who.handle, verb, response.Body.String())
		}
	}
	type bindingResult struct {
		Token             string
		BackgroundUploads bool
	}
	var sender, recipient bindingResult
	call(alice, "bind", "", chatInput{As: alice.handle, AllowFrom: bob.handle, KeepPaired: true}, &sender)
	call(bob, "bind", "", chatInput{As: bob.handle, AllowFrom: alice.handle, KeepPaired: true}, &recipient)
	if !sender.BackgroundUploads {
		t.Fatal("the persistent mailbox did not advertise background uploads")
	}
	aliceSession, err := alice.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bobSession, err := bob.agent.getSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bobResource := ownerChatResource(bobSession)
	bob.must(t, ctx, "/tray/revoke", input{ID: grantID(bobResource, aliceSession.User, actions.ChatFileAction)}, nil)

	contents := bytes.Repeat([]byte{'q'}, 2*chatUploadPartBytes+1)
	digest := sha256.Sum256(contents)
	path := filepath.Join(t.TempDir(), "background.txt")
	if err := os.WriteFile(path, contents, 0600); err != nil {
		t.Fatal(err)
	}
	in := chatInput{ID: "background-restart", To: bob.handle, UploadPath: path, Topic: "Transfer check"}
	var queued chatUploadProgress
	call(alice, "queue-file", sender.Token, in, &queued)
	if queued.Status != "queued" || queued.ID != in.ID || queued.Parts != 3 {
		t.Fatalf("unexpected enqueue: %+v", queued)
	}
	status := func(id string) chatUploadProgress {
		t.Helper()
		var out chatUploadProgress
		call(alice, "upload-status", sender.Token, chatInput{ID: id}, &out)
		return out
	}
	awaitStatus := func(id, state string) chatUploadProgress {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; {
			out := status(id)
			if out.Status == state {
				return out
			}
			if time.Now().After(deadline) || !wait(ctx, 100*time.Millisecond) {
				t.Fatalf("upload never reached %s: %+v", state, out)
			}
		}
	}
	waiting := awaitStatus(in.ID, "waiting")
	if waiting.NextPart != 0 || waiting.HashedBytes != int64(len(contents)) {
		t.Fatalf("source hashing or the grant gate failed: %+v", waiting)
	}
	var cancelled chatUploadProgress
	other := in
	other.ID = "background-cancel"
	call(alice, "queue-file", sender.Token, other, &queued)
	call(alice, "cancel-upload", sender.Token, chatInput{ID: other.ID}, &cancelled)
	if cancelled.Status != "cancelled" {
		t.Fatalf("pending upload was not cancelled: %+v", cancelled)
	}

	cfg := alice.agent.cfg
	alice.agent.Close()
	bob.must(t, ctx, "/tray/grant", input{Resource: bobResource, Handle: alice.handle, Capability: actions.ChatFileAction,
		Approval: "auto", ExpiresAt: time.Now().Add(time.Hour)}, nil)
	alice.agent, err = New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(alice.agent.Close)
	alice.api = alice.agent.Handler()
	alice.waitOnline(t, ctx)

	// The original local token is gone. No sender reconnects until the peer
	// has already received the file from the durable queue.
	var inbox struct{ Messages []actions.ChatNote }
	call(bob, "wait", recipient.Token, chatInput{WaitSeconds: 10}, &inbox)
	if len(inbox.Messages) != 1 || inbox.Messages[0].Attachment == nil ||
		inbox.Messages[0].Attachment.SHA256 != hex.EncodeToString(digest[:]) ||
		inbox.Messages[0].Topic == nil || inbox.Messages[0].Topic.Name != in.Topic {
		t.Fatalf("the background attachment was not published: %+v", inbox)
	}
	call(alice, "connect-managed", "", chatInput{As: alice.handle}, &sender)
	submitted := awaitStatus(in.ID, "submitted")
	if submitted.NextPart != submitted.Parts || submitted.MessageID != inbox.Messages[0].MessageID ||
		status(other.ID).Status != "cancelled" {
		t.Fatalf("restart did not preserve job outcomes: %+v", submitted)
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		var proof struct{ Parts []chatFilePartStatus }
		call(alice, "file-status", sender.Token, chatInput{MessageID: submitted.MessageID, PartCount: int(submitted.Parts)}, &proof)
		for _, part := range proof.Parts {
			if part.Status == "completed" && part.Attachment != nil && *part.Attachment == submitted.Attachment {
				return
			}
		}
		if time.Now().After(deadline) || !wait(ctx, 100*time.Millisecond) {
			t.Fatalf("the sender did not get a verified publication receipt: %+v", proof)
		}
	}
}

func TestChatBackgroundUploadFinishesSavedDigestAndChecksSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.txt")
	contents := bytes.Repeat([]byte{0x73}, 2*chatUploadPartBytes+1)
	if err := os.WriteFile(path, contents, 0600); err != nil {
		t.Fatal(err)
	}
	file, stamp, err := uploadSource(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	digest := sha256.New()
	digest.Write(contents[:chatUploadPartBytes])
	state, err := digest.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	expected := sha256.Sum256(contents)
	job := chatUploadJob{Source: stamp, HashState: state, chatUploadProgress: chatUploadProgress{
		Attachment: actions.ChatAttachment{Size: stamp.Size}, HashedBytes: chatUploadPartBytes,
	}}
	replacement := job
	if err := job.hashSource(t.Context(), file); err != nil ||
		job.Attachment.SHA256 != hex.EncodeToString(expected[:]) || job.Status != "uploading" {
		t.Fatalf("could not continue from the saved prefix: %+v, %v", job.chatUploadProgress, err)
	}
	modified := stamp.Modified.Add(2 * time.Second)
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	if err := replacement.hashSource(t.Context(), file); err != errChatUploadSourceChanged || replacement.Attachment.SHA256 != "" {
		t.Fatalf("a changed file kept its old prefix verification: %+v, %v", replacement.chatUploadProgress, err)
	}
}
