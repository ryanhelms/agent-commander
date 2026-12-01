package device

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type automaticFriendChatPreference struct {
	Client string `json:"client,omitempty"`
}

type automaticFriendChatStatus struct {
	Enabled bool `json:"enabled"`
	automaticFriendChatPreference
}

func validFriendChatClient(client string) bool {
	return client == "claude" || client == "codex"
}

func (m *Manager) automaticFriendChatPath() string {
	return filepath.Join(m.cfg.Dir, "automatic-friend-chat.json")
}

func (m *Manager) loadAutomaticFriendChat() error {
	b, err := os.ReadFile(m.automaticFriendChatPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read automatic friend chat preference: %w", err)
	}
	var preference automaticFriendChatPreference
	if err := json.Unmarshal(b, &preference); err != nil {
		return fmt.Errorf("read automatic friend chat preference: %w", err)
	}
	if preference.Client != "" && !validFriendChatClient(preference.Client) {
		return errors.New("invalid automatic friend chat provider preference")
	}
	m.automaticFriendChatClient = preference.Client
	return nil
}

func (m *Manager) changeAutomaticFriendChat(client string) (automaticFriendChatStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return automaticFriendChatStatus{}, errors.New("network helper is shutting down")
	}
	preference := automaticFriendChatPreference{Client: client}
	if client != m.automaticFriendChatClient {
		if err := save(m.automaticFriendChatPath(), preference); err != nil {
			return automaticFriendChatStatus{}, fmt.Errorf("save automatic friend chat preference: %w", err)
		}
		m.automaticFriendChatClient = client
		for _, agent := range m.agents {
			agent.setAutomaticFriendChat(client)
		}
	}
	return automaticFriendChatStatus{Enabled: client != "", automaticFriendChatPreference: preference}, nil
}

func (m *Manager) bindAutomaticFriendChat(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	var in *automaticFriendChatPreference
	if err := body(r, &in); err != nil {
		reply(w, nil, err)
		return
	}
	if in == nil || !validFriendChatClient(in.Client) {
		reply(w, nil, errors.New("select claude or codex for automatic friend chat"))
		return
	}
	status, err := m.changeAutomaticFriendChat(in.Client)
	reply(w, status, err)
}

func (m *Manager) unbindAutomaticFriendChat(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	var in *struct{}
	if err := body(r, &in); err != nil {
		reply(w, nil, err)
		return
	}
	if in == nil {
		reply(w, nil, errors.New("expected a JSON object"))
		return
	}
	status, err := m.changeAutomaticFriendChat("")
	reply(w, status, err)
}

// An explicitly named relay always takes precedence. Without one, a friend
// connect can search active relays only: similar handles on unrelated accounts
// must never pick a relay arbitrarily.
func (m *Manager) automaticFriendChatServer(w http.ResponseWriter, r *http.Request) (string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return "", errors.New("invalid request")
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var in struct{ As, Peer string }
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", errors.New("invalid request")
	}
	if in.Peer == "" {
		return "", nil
	}
	if !idPattern.MatchString(in.As) || !idPattern.MatchString(in.Peer) || in.As == in.Peer {
		return "", errors.New("provide your signed-in handle and a friend handle")
	}

	m.mu.Lock()
	agents := maps.Clone(m.agents)
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	results := make(chan string, len(agents))
	for id, agent := range agents {
		go func() {
			if agent.isAutomaticFriendChatPeer(ctx, in.As, in.Peer) {
				results <- id
				return
			}
			results <- ""
		}()
	}
	var selected string
	for range agents {
		select {
		case match := <-results:
			if match == "" {
				continue
			}
			if selected != "" {
				return "", errors.New("multiple connected relays match these handles; set AC_CHAT_SERVER to the intended relay")
			}
			selected = match
		case <-ctx.Done():
			return "", errors.New("could not check the connected relays; try again or set AC_CHAT_SERVER to the intended relay")
		}
	}
	if selected == "" {
		return "", errors.New("no connected relay has automatic friend chat for these handles")
	}
	return selected, nil
}
