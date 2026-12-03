package device

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const authKeyUnavailable = "Tailscale auth-key login is temporarily unavailable; use browser login"

func refusalTestManager() *Manager {
	// An explicit nonexistent path prevents a fallback to any real local CLI.
	return &Manager{cfg: ManagerConfig{Tailscale: "/dev/null/commander-no-tailscale"}}
}

func TestTailnetAuthKeyRefusalDirectMemory(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name, key, server, hostname string
		ctx                         context.Context
		pending                     bool
	}{
		{"key", "synthetic-secret", "https://example.invalid", "fixture", context.Background(), false},
		{"space", " ", "https://example.invalid", "", context.Background(), false},
		{"line break", "\n", "https://example.invalid", "", context.Background(), false},
		{"replacement character", "\ufffd", "https://example.invalid", "", context.Background(), false},
		{"invalid utf8", string([]byte{0xff}), "https://example.invalid", "", context.Background(), false},
		{"invalid other inputs", "synthetic-secret", "not a URL", "bad host", context.Background(), false},
		{"canceled", "synthetic-secret", "https://example.invalid", "", canceled, false},
		{"already pending", "synthetic-secret", "https://example.invalid", "", context.Background(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := refusalTestManager()
			m.tailnet.pending = tc.pending
			got, err := m.TailnetJoin(tc.ctx, tc.server, tc.key, tc.hostname)
			if got != nil || err == nil || err.Error() != authKeyUnavailable {
				t.Fatalf("key request did not receive the fixed refusal: result=%v err=%v", got, err)
			}
			if m.tailnet.pending != tc.pending {
				t.Fatal("key refusal changed pending state")
			}
		})
	}
}

func TestTailnetAuthKeyRefusalDoesNotStartCLI(t *testing.T) {
	f := newFakeCLI(t, needsLoginStatus)
	m := tailnetManager(t, f.path, nil)
	before, err := os.ReadDir(m.cfg.Dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.TailnetJoin(context.Background(), "https://example.invalid", "synthetic-secret", "")
	if err == nil || err.Error() != authKeyUnavailable {
		t.Fatalf("key request did not receive the fixed refusal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "args")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected CLI activity: %v", err)
	}
	after, err := os.ReadDir(m.cfg.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) || m.tailnet.pending {
		t.Fatal("key refusal changed device state or pending state")
	}
}

func TestTailnetJoinHandlerRejectsMalformedInputMemory(t *testing.T) {
	const marker = "synthetic-marker-must-not-be-reflected"
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"null object", []byte(`null`)},
		{"null auth key", []byte(`{"loginServer":"https://example.invalid","authKey":null}`)},
		{"duplicate key", []byte(`{"loginServer":"https://example.invalid","authKey":"` + marker + `","authKey":""}`)},
		{"case folded duplicate", []byte(`{"loginServer":"https://example.invalid","authKey":"` + marker + `","AUTHKEY":""}`)},
		{"reverse duplicate", []byte(`{"loginServer":"https://example.invalid","AUTHKEY":"","authKey":"` + marker + `"}`)},
		{"escaped duplicate", []byte(`{"loginServer":"https://example.invalid","auth\u004bey":"` + marker + `","authKey":""}`)},
		{"duplicate server", []byte(`{"loginServer":"https://example.invalid","LOGINSERVER":"https://example.invalid"}`)},
		{"trailing object", []byte(`{"loginServer":"https://example.invalid","authKey":"` + marker + `"} {}`)},
		{"unpaired surrogate", []byte(`{"loginServer":"https://example.invalid","authKey":"\ud800"}`)},
		{"invalid utf8", append([]byte(`{"loginServer":"https://example.invalid","authKey":"`), 0xff, '"', '}')},
		{"unknown field", []byte(`{"loginServer":"https://example.invalid","unknown":"` + marker + `"}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := refusalTestManager()
			w := httptest.NewRecorder()
			m.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/tray/tailnet-join", bytes.NewReader(tc.body)))
			var reply struct {
				OK    bool   `json:"ok"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
				t.Fatalf("invalid response envelope: %v", err)
			}
			if w.Code != http.StatusBadRequest || reply.OK || reply.Error != "invalid request" || strings.Contains(w.Body.String(), marker) {
				t.Fatalf("malformed input was not rejected generically: status=%d response=%s", w.Code, w.Body.String())
			}
			if m.tailnet.pending {
				t.Fatal("invalid input changed pending state")
			}
		})
	}
}

func TestTailnetJoinHandlerKeyRefusalAndEmptyPathMemory(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"key", `{"loginServer":"https://example.invalid","authKey":"synthetic-secret"}`, authKeyUnavailable},
		{"space key", `{"loginServer":"https://example.invalid","authKey":" "}`, authKeyUnavailable},
		{"valid replacement", `{"loginServer":"https://example.invalid","authKey":"\ufffd"}`, authKeyUnavailable},
		{"null optional fields and key", `{"loginServer":null,"hostname":null,"tag":null,"authKey":"synthetic-secret"}`, authKeyUnavailable},
		{"null optional fields without key", `{"loginServer":"https://example.invalid","hostname":null,"tag":null}`, errTailscaleMissing.Error()},
		{"omitted key", `{"loginServer":"https://example.invalid"}`, errTailscaleMissing.Error()},
		{"empty key", `{"loginServer":"https://example.invalid","authKey":""}`, errTailscaleMissing.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := refusalTestManager()
			w := httptest.NewRecorder()
			m.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/tray/tailnet-join", strings.NewReader(tc.body)))
			var reply struct {
				OK    bool   `json:"ok"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
			if w.Code != http.StatusBadRequest || reply.OK || reply.Error != tc.want || strings.Contains(w.Body.String(), "synthetic-secret") {
				t.Fatalf("unexpected handler response: status=%d error=%q", w.Code, reply.Error)
			}
			if m.tailnet.pending {
				t.Fatal("request left pending state set")
			}
		})
	}
}
