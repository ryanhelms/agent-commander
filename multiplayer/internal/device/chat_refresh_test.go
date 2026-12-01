package device

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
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
