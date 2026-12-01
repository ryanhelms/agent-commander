package device

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/identity"
)

func automaticFriendChatRequest(t *testing.T, m *Manager, verb, body string) (*httptest.ResponseRecorder, automaticFriendChatStatus) {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/chat/"+verb, strings.NewReader(body))
	req.Header.Set("X-Commander-Server", "not-a-saved-relay")
	m.Handler().ServeHTTP(w, req)
	var response struct {
		OK   bool
		Data automaticFriendChatStatus
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("%s returned invalid JSON: %v (%s)", verb, err, w.Body.String())
	}
	if response.OK != (w.Code == http.StatusOK) {
		t.Fatalf("%s returned an inconsistent status: %d %s", verb, w.Code, w.Body.String())
	}
	return w, response.Data
}

func assertAutomaticFriendChatClient(t *testing.T, a *Agent, want string) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.automaticFriendChatClient != want {
		t.Errorf("provider = %q, want %q", a.automaticFriendChatClient, want)
	}
	if a.creds.Session.User != "" {
		t.Error("changing the preference signed in a relay")
	}
}

func TestAutomaticFriendChatAppliesToExistingAndLaterRelays(t *testing.T) {
	m := testManager(t)
	add := func(url string) string {
		t.Helper()
		raw, errText := call(t, m.Handler(), "server-add", map[string]string{"url": url})
		var server ServerSummary
		if errText != "" || json.Unmarshal(raw, &server) != nil || server.ID == "" {
			t.Fatalf("add relay: %s %s", errText, raw)
		}
		return server.ID
	}
	firstID, secondID := add("https://alpha.example.test"), add("https://beta.example.test")
	first, second := waitManagerAgent(t, m, firstID), waitManagerAgent(t, m, secondID)
	assertAutomaticFriendChatClient(t, first, "")
	assertAutomaticFriendChatClient(t, second, "")
	explicit := &managedChat{}
	first.mu.Lock()
	first.policy.ManagedChat = explicit
	first.mu.Unlock()

	if w, status := automaticFriendChatRequest(t, m, "bind-friends", `{"client":"claude"}`); w.Code != http.StatusOK || !status.Enabled || status.Client != "claude" {
		t.Fatalf("enable: %d %s", w.Code, w.Body.String())
	}
	assertAutomaticFriendChatClient(t, first, "claude")
	assertAutomaticFriendChatClient(t, second, "claude")
	thirdID := add("https://gamma.example.test")
	assertAutomaticFriendChatClient(t, waitManagerAgent(t, m, thirdID), "claude")

	cfg := m.cfg
	m.Close()
	restarted, err := NewManager(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Close)
	for _, id := range []string{firstID, secondID, thirdID} {
		assertAutomaticFriendChatClient(t, waitManagerAgent(t, restarted, id), "claude")
	}
	first.mu.Lock()
	preserved := first.policy.ManagedChat == explicit
	first.mu.Unlock()
	if !preserved {
		t.Error("the preference replaced an explicit pairing")
	}

	if w, status := automaticFriendChatRequest(t, restarted, "unbind-friends", `{}`); w.Code != http.StatusOK || status.Enabled || status.Client != "" {
		t.Fatalf("disable: %d %s", w.Code, w.Body.String())
	}
	for _, id := range []string{firstID, secondID, thirdID} {
		assertAutomaticFriendChatClient(t, waitManagerAgent(t, restarted, id), "")
	}
	restarted.Close()
	reopened, err := NewManager(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	assertAutomaticFriendChatClient(t, waitManagerAgent(t, reopened, firstID), "")
}

func TestAutomaticFriendChatRejectsInvalidRequestsAndFailedSaves(t *testing.T) {
	m := testManager(t)
	agent := &Agent{}
	m.agents["test"] = agent
	for _, pair := range [][2]string{
		{"bind-friends", `{"client":"shell"}`},
		{"bind-friends", `{"client":"codex","server":"one-relay"}`},
		{"bind-friends", `{"client":"codex"} {}`},
		{"bind-friends", `null`},
		{"unbind-friends", `{"client":"codex"}`},
		{"unbind-friends", `null`},
		{"unbind-friends", `{} {}`},
	} {
		if w, _ := automaticFriendChatRequest(t, m, pair[0], pair[1]); w.Code != http.StatusBadRequest {
			t.Fatalf("%s accepted %s", pair[0], pair[1])
		}
	}
	if _, err := os.Stat(m.automaticFriendChatPath()); !os.IsNotExist(err) {
		t.Fatalf("invalid request modified the preference: %v", err)
	}
	if w, _ := automaticFriendChatRequest(t, m, "bind-friends", `{"client":"codex"}`); w.Code != http.StatusOK {
		t.Fatalf("enable: %d %s", w.Code, w.Body.String())
	}
	assertAutomaticFriendChatClient(t, agent, "codex")

	if err := os.Remove(m.automaticFriendChatPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(m.automaticFriendChatPath(), 0700); err != nil {
		t.Fatal(err)
	}
	if w, _ := automaticFriendChatRequest(t, m, "unbind-friends", `{}`); w.Code != http.StatusBadRequest {
		t.Fatalf("failed save was reported as success: %d %s", w.Code, w.Body.String())
	}
	assertAutomaticFriendChatClient(t, agent, "codex")
}

func TestAutomaticFriendChatRoutesToUniqueAcceptedFriend(t *testing.T) {
	m := testManager(t)
	addFixture := func(server, handle string, accepted bool) *atomic.Bool {
		t.Helper()
		var friendship atomic.Bool
		friendship.Store(accepted)
		user := "owner-" + server
		relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/profile":
				_ = json.NewEncoder(w).Encode(control.User{User: user, Handle: handle})
			case "/v1/friends":
				status := "incoming"
				if friendship.Load() {
					status = "accepted"
				}
				_ = json.NewEncoder(w).Encode(map[string][]Friend{
					"friends": {{User: "peer-" + server, Handle: "friend", Status: status}},
				})
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(relay.Close)
		m.servers = append(m.servers, Server{ID: server, URL: relay.URL})
		m.agents[server] = &Agent{
			cfg: Config{ServerID: server, Relay: relay.URL, Dir: t.TempDir()}, http: relay.Client(),
			creds: credentials{Session: identity.Session{
				User: user, Device: "device-" + server, ExpiresAt: time.Now().Add(time.Hour),
			}},
			automaticFriendChatClient: "codex",
			friendChatAppliedFor:      user,
		}
		return &friendship
	}
	pending := addFixture("first", "mine", false)
	addFixture("second", "mine", true)
	addFixture("other-account", "different", true)
	connect := func(server, handle, peer string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/chat/connect-managed",
			strings.NewReader(`{"as":"`+handle+`","peer":"`+peer+`"}`))
		if server != "" {
			req.Header.Set("X-Commander-Server", server)
		}
		w := httptest.NewRecorder()
		m.Handler().ServeHTTP(w, req)
		return w
	}
	expectRelay := func(w *httptest.ResponseRecorder, want string) {
		t.Helper()
		var response struct {
			Data struct{ Server, Token string }
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil ||
			response.Data.Server != want || response.Data.Token == "" {
			t.Fatalf("expected a binding on %q, got %d %s", want, w.Code, w.Body.String())
		}
	}
	expectRelay(connect("", "mine", "friend"), "second")
	expectRelay(connect("", "different", "friend"), "other-account")
	if w := connect("", "mine", "other"); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown peer was routed: %d %s", w.Code, w.Body.String())
	}

	pending.Store(true)
	if w := connect("", "mine", "friend"); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "AC_CHAT_SERVER") {
		t.Fatalf("ambiguous binding did not ask for a specific relay: %d %s", w.Code, w.Body.String())
	}
	expectRelay(connect("first", "mine", "friend"), "first")
}
