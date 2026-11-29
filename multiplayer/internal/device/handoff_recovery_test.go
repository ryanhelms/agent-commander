package device

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/devicekeys"
)

func recoveryRequester(t *testing.T, executions *int) *Agent {
	t.Helper()
	a := newRequester(t, []control.Resource{{ID: "shared", Workspace: "workspace", Actions: []string{"agent.handoff"}}}, false,
		func(c control.Child, _ json.RawMessage) any {
			(*executions)++
			return map[string]any{"run": c.ID, "deliveredAt": "2026-11-28T18:00:00Z"}
		})
	a.creds.Session.AccessToken = "original-access-token"
	a.creds.Session.RefreshToken = "original-refresh-token"
	store, err := devicekeys.Directory(filepath.Join(a.cfg.Dir, "secrets"))
	if err != nil {
		t.Fatal(err)
	}
	a.cfg.Secrets = store
	return a
}

func TestWorkspaceRecoveryStopsReplayingAfterItsBound(t *testing.T) {
	executions := 0
	a := recoveryRequester(t, &executions)
	relay := a.http.Transport.(relayTransport)
	posts := 0
	a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/submissions" {
			posts++
			http.Error(w, "link unavailable", http.StatusServiceUnavailable)
			return
		}
		relay.ServeHTTP(w, r)
	})}
	s := a.creds.Session
	intent := recoveryIntent()
	if result, err := a.submit(t.Context(), s, intent); err != nil || firstRow(result)["state"] != "recovering" {
		t.Fatalf("initial recovery result %v, error %v", result, err)
	}
	var result any
	for range maxHandoffReplays + 2 {
		var err error
		if result, err = a.receipt(t.Context(), s, intent.ID); err != nil {
			t.Fatal(err)
		}
	}
	if firstRow(result)["status"] != "uncertain" || posts != 1+maxHandoffReplays || executions != 0 {
		t.Fatalf("bounded recovery result %v, posts %d, executions %d", result, posts, executions)
	}
}

func recoveryIntent() Submit {
	return Submit{ID: "stable-request", Targets: []Target{{
		Resource: "shared", Action: "agent.handoff", Payload: json.RawMessage(`{"title":"Check","task":"Check the current revision"}`),
	}}}
}

func TestWorkspaceSubmissionReconcilesCommittedResponseLoss(t *testing.T) {
	executions := 0
	a := recoveryRequester(t, &executions)
	relay := a.http.Transport.(relayTransport)
	var calls []string
	a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/submissions":
			calls = append(calls, "post")
			relay.ServeHTTP(httptest.NewRecorder(), r)
			http.Error(w, "response lost after commit", http.StatusServiceUnavailable)
		case strings.HasPrefix(r.URL.Path, "/v1/submissions/"):
			calls = append(calls, "receipt")
			relay.ServeHTTP(w, r)
		default:
			relay.ServeHTTP(w, r)
		}
	})}
	result, err := a.submit(t.Context(), a.creds.Session, recoveryIntent())
	if err != nil || firstRow(result)["status"] != "completed" {
		t.Fatalf("reconcile original signed result: %v, %v", result, err)
	}
	if executions != 1 || !slices.Equal(calls, []string{"post", "receipt"}) {
		t.Fatalf("execution count %d, relay calls %v", executions, calls)
	}
}

func TestWorkspaceSubmissionReconcilesAfterRenewingSameDevice(t *testing.T) {
	for _, tc := range []struct {
		name      string
		refreshOK bool
	}{
		{name: "renewed", refreshOK: true},
		{name: "rejected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executions := 0
			a := recoveryRequester(t, &executions)
			relay := a.http.Transport.(relayTransport)
			fresh := a.creds.Session
			fresh.AccessToken, fresh.RefreshToken = "new-access-token", "new-refresh-token"
			fresh.ExpiresAt = time.Now().Add(time.Hour)
			var calls []string
			var original []byte
			a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/v1/auth/refresh":
					calls = append(calls, "refresh")
					if !tc.refreshOK {
						http.Error(w, "refresh rejected", http.StatusForbidden)
						return
					}
					_ = json.NewEncoder(w).Encode(fresh)
				case r.Method == http.MethodPost && r.URL.Path == "/v1/submissions":
					wire, err := io.ReadAll(r.Body)
					if err != nil {
						t.Fatal(err)
					}
					calls = append(calls, "post")
					if original == nil {
						original = wire
						http.Error(w, "device authentication required", http.StatusUnauthorized)
						return
					}
					if r.Header.Get("Authorization") != "Bearer "+fresh.AccessToken || !bytes.Equal(wire, original) {
						t.Fatal("replay changed identity or frozen wire")
					}
					r.Body = io.NopCloser(bytes.NewReader(wire))
					relay.ServeHTTP(w, r)
				case strings.HasPrefix(r.URL.Path, "/v1/submissions/"):
					calls = append(calls, "receipt")
					if r.Header.Get("Authorization") != "Bearer "+fresh.AccessToken {
						t.Fatal("receipt used the rejected token")
					}
					relay.ServeHTTP(w, r)
				default:
					relay.ServeHTTP(w, r)
				}
			})}
			result, err := a.submit(t.Context(), a.creds.Session, recoveryIntent())
			if !tc.refreshOK {
				if err == nil || executions != 0 || !slices.Equal(calls, []string{"post", "refresh"}) {
					t.Fatalf("terminal authorization result %v, error %v, executions %d, calls %v", result, err, executions, calls)
				}
				return
			}
			if err != nil || result == nil || executions != 1 || !slices.Equal(calls, []string{"post", "refresh", "receipt", "post"}) {
				t.Fatalf("recovered submission result %v, error %v, executions %d, calls %v", result, err, executions, calls)
			}
		})
	}
}

func TestWorkspaceTrayKeepsRequestDuringOutage(t *testing.T) {
	executions := 0
	a := recoveryRequester(t, &executions)
	relay := a.http.Transport.(relayTransport)
	offline := true
	var original []byte
	a.http.Transport = relayTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/submissions" {
			wire, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if original == nil {
				original = wire
			} else if !bytes.Equal(wire, original) {
				t.Fatal("outage changed the frozen operation")
			}
			r.Body = io.NopCloser(bytes.NewReader(wire))
		}
		if offline && strings.HasPrefix(r.URL.Path, "/v1/submissions") {
			http.Error(w, "link unavailable", http.StatusServiceUnavailable)
			return
		}
		relay.ServeHTTP(w, r)
	})}
	h := a.Handler()
	submitted, why := call(t, h, "send", input{
		Resource: "shared", Capability: "agent.handoff", Payload: recoveryIntent().Targets[0].Payload,
	})
	var pending struct {
		ID, Request, Status, State string
	}
	if err := json.Unmarshal(submitted, &pending); why != "" || err != nil || pending.Status != "running" ||
		pending.State != "recovering" || pending.Request == "" || pending.ID == "" {
		t.Fatalf("recovering tray reply %s, error %s, decode %v", submitted, why, err)
	}
	offline = false
	a.pollReceipts(t.Context())
	var history struct {
		Handoffs []struct {
			Request, Child, Status, DeliveredAt string
		}
	}
	data, why := call(t, h, "handoffs", input{})
	if err := json.Unmarshal(data, &history); why != "" || err != nil || len(history.Handoffs) != 1 {
		t.Fatalf("handoff history %s, error %s, decode %v", data, why, err)
	}
	item := history.Handoffs[0]
	if item.Request != pending.Request || item.Child != pending.ID || item.Status != "completed" ||
		item.DeliveredAt == "" || executions != 1 {
		t.Fatalf("completed original: %+v, executions %d", item, executions)
	}
}
