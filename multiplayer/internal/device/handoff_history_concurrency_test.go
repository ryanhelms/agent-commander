package device

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/control"
)

func historyRequester(t *testing.T) *Agent {
	t.Helper()
	a := newRequester(t, []control.Resource{{ID: "workspace", Actions: []string{"agent.handoff"}}},
		false, func(control.Child, json.RawMessage) any {
			return map[string]any{"state": "delivered", "deliveredAt": "2026-11-28T18:00:00Z"}
		})
	_, err := call(t, a.Handler(), "send", input{
		Resource: "workspace", Capability: "agent.handoff",
		Payload: json.RawMessage(`{"title":"Verify","task":"Verify the workspace"}`),
	})
	if err != "" {
		t.Fatalf("seed handoff history: %s", err)
	}
	return a
}

func TestTrayHistoryDoesNotWaitForEditLock(t *testing.T) {
	a := historyRequester(t)
	a.edit.Lock()
	defer a.edit.Unlock()
	for _, verb := range []string{"sent", "handoffs"} {
		t.Run(verb, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				w := httptest.NewRecorder()
				a.Handler().ServeHTTP(w, httptest.NewRequestWithContext(ctx, "POST", "/tray/"+verb, strings.NewReader("{}")))
				done <- w
			}()
			select {
			case w := <-done:
				var response struct {
					Data map[string][]map[string]any
				}
				if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || len(response.Data[verb]) != 1 {
					t.Fatalf("read existing history: %s", w.Body.String())
				}
			case <-ctx.Done():
				t.Fatal("history read waited for the tray edit lock")
			}
		})
	}
}

func TestTrayHistoryDoesNotMarkServerUsed(t *testing.T) {
	a := historyRequester(t)
	used := time.Unix(100, 0)
	m := &Manager{
		cfg:     ManagerConfig{Dir: t.TempDir()},
		servers: []Server{{ID: a.cfg.ServerID, LastUsedAt: used}},
		agents:  map[string]*Agent{a.cfg.ServerID: a},
	}
	for _, verb := range []string{"sent", "handoffs"} {
		if _, err := call(t, m.Handler(), verb, map[string]string{"server": a.cfg.ServerID}); err != "" {
			t.Fatalf("read %s: %s", verb, err)
		}
	}
	if actual := m.servers[0].LastUsedAt; !actual.Equal(used) {
		t.Fatalf("quiet history read changed last used from %s to %s", used, actual)
	}
}

func TestTrayHandoffSendCompletesDuringSlowHistoryRead(t *testing.T) {
	a := historyRequester(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	entered := make(chan struct{})
	resume := make(chan struct{})
	historyDone := make(chan struct{})
	defer func() {
		close(resume)
		<-historyDone
	}()
	relay := a.http.Transport.(relayTransport)
	a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/friends" {
			close(entered)
			select {
			case <-resume:
			case <-r.Context().Done():
				return
			}
		}
		relay.ServeHTTP(w, r)
	})}
	go func() {
		defer close(historyDone)
		a.Handler().ServeHTTP(httptest.NewRecorder(),
			httptest.NewRequestWithContext(ctx, "POST", "/tray/handoffs", strings.NewReader("{}")))
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("history never reached the slow relay read")
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		body := strings.NewReader(`{"resource":"workspace","capability":"agent.handoff","payload":{"title":"Second handoff","task":"Verify the revision"}}`)
		a.Handler().ServeHTTP(w, httptest.NewRequestWithContext(ctx, "POST", "/tray/send", body))
		done <- w
	}()
	select {
	case w := <-done:
		var response struct {
			Data struct {
				DeliveredAt string
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Data.DeliveredAt == "" {
			t.Fatalf("send did not return a signed delivery: %s", w.Body.String())
		}
	case <-ctx.Done():
		t.Fatal("handoff waited for the slow history read")
	}
}

func TestTrayHandoffHistoryRejectsIdentityChangeDuringRead(t *testing.T) {
	a := historyRequester(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	entered := make(chan struct{})
	resume := make(chan struct{})
	relay := a.http.Transport.(relayTransport)
	a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/friends" {
			close(entered)
			select {
			case <-resume:
			case <-r.Context().Done():
				return
			}
		}
		relay.ServeHTTP(w, r)
	})}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, httptest.NewRequestWithContext(ctx, "POST", "/tray/handoffs", strings.NewReader("{}")))
		done <- w
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("history never reached the relay request")
	}
	a.mu.Lock()
	a.creds.Session.User = "another-account"
	a.mu.Unlock()
	close(resume)
	select {
	case w := <-done:
		var response struct {
			Data  json.RawMessage
			Error string
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Error != "local identity changed" || len(response.Data) != 0 && string(response.Data) != "null" {
			t.Fatalf("history returned across an identity change: %s", w.Body.String())
		}
	case <-ctx.Done():
		t.Fatal("history did not return after the account changed")
	}
}
