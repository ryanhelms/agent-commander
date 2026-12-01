package device

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/devicekeys"
)

func TestChatFileContinuesAfterReadAuthorizationRefresh(t *testing.T) {
	for _, tc := range []struct {
		name       string
		pathPrefix string
		concurrent bool
		revoke     bool
		rejectPost bool
		refreshes  int
	}{
		{name: "same-device refresh during key lookup", pathPrefix: "/v1/identity/devices/", refreshes: 1},
		{name: "concurrent refresh during key lookup", pathPrefix: "/v1/identity/devices/", concurrent: true},
		{name: "catalog refresh", pathPrefix: "/v1/resources", refreshes: 1},
		{name: "revoked refresh prevents submission", pathPrefix: "/v1/identity/devices/", revoke: true, refreshes: 1},
		{name: "grant changes after catalog selection", pathPrefix: "/v1/submissions", rejectPost: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const fileID = "refresh-transfer"
			const bindingToken = "local-chat-binding"
			const partSize = 32 << 10
			contents := bytes.Repeat([]byte{0x89}, partSize+1)
			digest := sha256.Sum256(contents)
			var accepted []int64
			var logicalID string
			resources := []control.Resource{{
				ID: "chat-recipient", Handle: "sam", Kind: "agent", Actions: []string{actions.ChatFileAction},
			}}
			a := newRequester(t, resources, false, func(child control.Child, payload json.RawMessage) any {
				var part actions.ChatFilePart
				if err := json.Unmarshal(payload, &part); err != nil || !part.Valid() ||
					part.MessageID != logicalID || child.Parent != chatFileOperation(logicalID, part.Index, 0) ||
					!bytes.Equal(part.Data, contents[part.Index*partSize:min((part.Index+1)*partSize, int64(len(contents)))]) {
					t.Fatalf("the relay accepted the wrong part: index %d message %s, %v", part.Index, part.MessageID, err)
				}
				accepted = append(accepted, part.Index)
				return map[string]any{"messageId": logicalID, "status": "completed"}
			})
			store, err := devicekeys.Directory(filepath.Join(a.cfg.Dir, "secrets"))
			if err != nil {
				t.Fatal(err)
			}
			a.cfg.Secrets = store
			a.creds.Session.AccessToken, a.creds.Session.RefreshToken = "old-access", "old-refresh"
			fresh := a.creds.Session
			fresh.AccessToken, fresh.RefreshToken = "fresh-access", "fresh-refresh"
			a.chat = chatBinding{
				user: fresh.User, device: fresh.Device, resource: "chat-sender", peer: resources[0].Owner,
				peerHandle: "sam", token: bindingToken, expires: time.Now().Add(time.Hour),
			}
			logicalID = key(a.chat.resource + "\x00" + a.chat.peer + "\x00file\x00" + fileID)
			relay := a.http.Transport.(relayTransport)
			denied := false
			refreshes := 0
			catalogReads := 0
			a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/resources" {
					catalogReads++
				}
				switch {
				case r.URL.Path == "/v1/auth/refresh":
					refreshes++
					if tc.revoke {
						http.Error(w, "refresh revoked", http.StatusForbidden)
						return
					}
					_ = json.NewEncoder(w).Encode(fresh)
					return
				case len(accepted) == 1 && strings.HasPrefix(r.URL.Path, tc.pathPrefix) && !denied:
					if r.Header.Get("Authorization") != "Bearer old-access" {
						t.Fatal("fixture did not start with the old token")
					}
					denied = true
					if tc.rejectPost {
						w.WriteHeader(http.StatusForbidden)
						_ = json.NewEncoder(w).Encode(map[string]string{"error": "access denied"})
						return
					}
					if tc.concurrent {
						a.authMu.Lock()
						a.mu.Lock()
						a.creds.Session = fresh
						a.mu.Unlock()
						a.authMu.Unlock()
					}
					http.Error(w, "stale access token", http.StatusUnauthorized)
					return
				case denied && r.Header.Get("Authorization") != "Bearer fresh-access":
					t.Fatalf("retried %s using stale credentials", r.URL.Path)
				}
				relay.ServeHTTP(w, r)
			})}

			api := a.Handler()
			send := func(index int64) (string, string) {
				t.Helper()
				part := actions.ChatFilePart{
					ChatAttachment: actions.ChatAttachment{Name: "sample.bin", Size: int64(len(contents)), SHA256: hex.EncodeToString(digest[:])},
					Index:          index,
					Data:           contents[index*partSize : min((index+1)*partSize, int64(len(contents)))],
				}
				raw, err := json.Marshal(chatInput{To: "sam", ID: fileID, File: &part})
				if err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequest("POST", "/chat/file-part", bytes.NewReader(raw)).WithContext(t.Context())
				req.Header.Set("Authorization", "Bearer "+bindingToken)
				res := httptest.NewRecorder()
				api.ServeHTTP(res, req)
				var result struct {
					Data  struct{ MessageID string }
					Error string
				}
				if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				return result.Data.MessageID, result.Error
			}

			firstID, problem := send(0)
			if problem != "" || firstID != logicalID {
				t.Fatalf("first part: ID %q, error %q", firstID, problem)
			}
			secondID, problem := send(1)
			wantCatalogReads := 2
			if tc.pathPrefix == "/v1/resources" {
				wantCatalogReads++ // A 401 requires one authenticated retry.
			}
			if catalogReads != wantCatalogReads {
				t.Fatalf("catalog reads = %d, want %d for two attachment parts", catalogReads, wantCatalogReads)
			}
			if !denied || refreshes != tc.refreshes {
				t.Fatalf("refresh path: rejected %t, refresh count %d", denied, refreshes)
			}
			if tc.revoke || tc.rejectPost {
				if problem == "" || !slices.Equal(accepted, []int64{0}) {
					t.Fatalf("revoked grant or identity continued: error %q, parts %v", problem, accepted)
				}
				if tc.rejectPost && !strings.Contains(problem, "relay HTTP 403: access denied") {
					t.Fatalf("submission did not preserve the relay denial: %q", problem)
				}
				return
			}
			if problem != "" || secondID != firstID || !slices.Equal(accepted, []int64{0, 1}) {
				t.Fatalf("transfer did not continue in place: ID %q, error %q, parts %v", secondID, problem, accepted)
			}
		})
	}
}

func TestChatFileWindowUsesOneLookupAndKeepsPartResults(t *testing.T) {
	resources := []control.Resource{{
		ID: "chat-recipient", Handle: "sam", Kind: "agent", Actions: []string{actions.ChatFileAction},
	}}
	a := newRequester(t, resources, false, func(_ control.Child, raw json.RawMessage) any {
		var part actions.ChatFilePart
		if err := json.Unmarshal(raw, &part); err != nil || !part.Valid() {
			t.Errorf("invalid file part accepted by relay: %v", err)
		}
		return map[string]any{"messageId": part.MessageID, "status": "completed"}
	})
	s := a.creds.Session
	binding := chatBinding{user: s.User, device: s.Device, resource: "chat-sender", peer: resources[0].Owner,
		peerHandle: "sam", token: newID(), expires: time.Now().Add(time.Hour)}
	a.chat = binding
	const partBytes = 32 << 10
	contents := bytes.Repeat([]byte{0x61}, 2*partBytes+7)
	digest := sha256.Sum256(contents)
	attachment := actions.ChatAttachment{Name: "window.txt", Size: int64(len(contents)), SHA256: hex.EncodeToString(digest[:])}
	parts := []actions.ChatFilePart{
		{ChatAttachment: attachment, Index: 0, Data: contents[:partBytes]},
		{ChatAttachment: attachment, Index: 1, Data: contents[partBytes : 2*partBytes]},
	}
	logical := key(binding.resource + "\x00" + binding.peer + "\x00file\x00batch")
	refuse := chatFileOperation(logical, 0, 0)
	catalogReads := 0
	var mu sync.Mutex
	relay := a.http.Transport.(relayTransport)
	a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/v1/resources" {
			catalogReads++
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v1/submissions" {
			var envelope outbound
			if err := json.NewDecoder(r.Body).Decode(&envelope); err != nil {
				t.Errorf("invalid submission: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if envelope.ID == refuse {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "access denied"})
				return
			}
			raw, _ := json.Marshal(envelope)
			r.Body = io.NopCloser(bytes.NewReader(raw))
		}
		relay.ServeHTTP(w, r)
	})}
	window := chatInput{To: "sam", ID: "batch", Files: parts}
	raw, err := json.Marshal(window)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/chat/file-parts", bytes.NewReader(raw)).WithContext(t.Context())
	req.Header.Set("Authorization", "Bearer "+binding.token)
	res := httptest.NewRecorder()
	a.Handler().ServeHTTP(res, req)
	var response struct {
		OK   bool
		Data []chatPartOutcome
	}
	if err := json.Unmarshal(res.Body.Bytes(), &response); err != nil || !response.OK || len(response.Data) != 2 {
		t.Fatalf("invalid window response: %s, %v", res.Body.String(), err)
	}
	if catalogReads != 1 || !strings.Contains(response.Data[0].Error, "403: access denied") ||
		response.Data[1].Data["messageId"] != logical {
		t.Fatalf("lookup count %d and ordered window outcomes %+v", catalogReads, response.Data)
	}
	window.Files[1].Index = 2
	if _, err := a.sendChatFileWindow(t.Context(), s, binding, window); err == nil || catalogReads != 1 {
		t.Fatal("a window with a gap performed relay work")
	}
}
