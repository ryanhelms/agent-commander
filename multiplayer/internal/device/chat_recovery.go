package device

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/identity"
)

var checkpointPairingID = regexp.MustCompile("^[a-z0-9]{32,64}$")

func (a *Agent) chatCheckpointPath(s identity.Session) string {
	return filepath.Join(a.cfg.Dir, "chat-receiver-"+key(a.cfg.Relay+"\x00"+s.User+"\x00"+s.Device)+".json")
}

func (a *Agent) readChatCheckpoint(s identity.Session) (*managedChat, error) {
	b, err := os.ReadFile(a.chatCheckpointPath(s))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseChatCheckpoint(b, s)
}

// parseChatCheckpoint is shared by live recovery and non-authoritative staging.
func parseChatCheckpoint(b []byte, s identity.Session) (*managedChat, error) {
	var receiver *managedChat
	if err := json.Unmarshal(b, &receiver); err != nil {
		return nil, errors.New("invalid AC Chat receiver checkpoint")
	}
	if receiver != nil && (!checkpointPairingID.MatchString(receiver.PairingID) || receiver.Device != s.Device ||
		receiver.Resource != ownerChatResource(s) || receiver.Peer == "" || receiver.Peer == s.User ||
		!idPattern.MatchString(receiver.Handle) || !idPattern.MatchString(receiver.PeerHandle)) {
		return nil, errors.New("AC Chat receiver checkpoint does not match the signed-in device")
	}
	return receiver, nil
}

// Older helpers can rewrite localPolicy without its chat fields. The separate
// file retains only the explicitly opted-in persistent receiver and its cursor.
func (a *Agent) saveManagedChatPolicy(s identity.Session, next localPolicy) error {
	checkpoint := next.ManagedChat
	if checkpoint != nil && checkpoint.PairingID == "" {
		checkpoint = nil
	}
	path := a.chatCheckpointPath(s)
	if checkpoint != nil {
		if err := save(path, checkpoint); err != nil {
			return err
		}
	} else if b, err := os.ReadFile(path); !errors.Is(err, os.ErrNotExist) && !bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		if err := save(path, nil); err != nil {
			return err
		}
	}
	return save(a.policyPath(s.User), next)
}

// A checkpoint is not a grant. With the same signed-in device, ask the relay
// to renew the original pairing before opening a delivery session. POST cannot
// recreate a missing pairing or replace a newer one.
func (a *Agent) recoverManagedChatPolicy(ctx context.Context, s identity.Session) error {
	a.edit.Lock()
	defer a.edit.Unlock()
	a.managedChatMu.Lock()
	defer a.managedChatMu.Unlock()
	a.mu.Lock()
	registered, session := a.policy.ManagedChat, a.creds.Session
	a.mu.Unlock()
	if registered != nil || session.User != s.User || session.Device != s.Device {
		return nil
	}
	receiver, err := a.readChatCheckpoint(s)
	if err != nil {
		a.logger().Warn("chat_receiver_checkpoint_unavailable", "error", errText(err))
		return nil
	}
	if receiver == nil {
		return nil
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var window control.ChatPairingWindow
	err = a.changeChatPairing(probe, s, *receiver, http.MethodPost, &window)
	if chatPairingUnavailable(err) {
		return save(a.chatCheckpointPath(s), nil)
	}
	if err != nil {
		return err
	}
	return a.saveChatPairing(s, receiver, window)
}
