//go:build darwin || linux

package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agentcommander/internal/hosted"
)

const protectedRunPath = "/v1/protected-runs"

func TestProtectedRunMemoryInputAndNoEffects(t *testing.T) {
	f := newMemoryDelegationFixture()
	// A populated receipt with a conflicting intent cannot affect the refusal.
	f.s.credentials.Receipts[receiptKey("", protectedRunPath, "same-key")] = retryReceipt{Intent: "unrelated", Target: f.run.ID}
	before := memoryState(t, f.s)
	credentials, err := json.Marshal(f.s.credentials)
	if err != nil {
		t.Fatal(err)
	}
	const prefix, suffix = `{"project_id":"p","task":"`, `"}`
	limitBody := prefix + strings.Repeat("x", (1<<20)-len(prefix)-len(suffix)) + suffix
	cases := []struct {
		name string
		body string
		code int
	}{
		{"valid", `{"project_id":"missing-project","task":"work"}`, 503},
		{"opaque project id", `{"project_id":"legacy-id","task":"work","client":"","idempotency_key":"same-key"}`, 503},
		{"replacement character", "{\"project_id\":\"\ufffd\",\"task\":\"\ufffd\"}", 503},
		{"escaped replacement character", `{"project_id":"\ufffd","task":"\ufffd"}`, 503},
		{"escaped exact field", `{"project_\u0069d":"p","task":"work"}`, 503},
		{"maximum body", limitBody, 503},
		{"oversized body", limitBody + " ", 400},
		{"256 byte key", `{"project_id":"p","task":"t","idempotency_key":"` + strings.Repeat("é", 128) + `"}`, 503},
		{"257 byte key", `{"project_id":"p","task":"t","idempotency_key":"` + strings.Repeat("é", 128) + `x"}`, 400},
		{"missing project", `{"task":"work"}`, 400},
		{"missing task", `{"project_id":"p"}`, 400},
		{"blank project", `{"project_id":"\u2003","task":"work"}`, 400},
		{"blank task", `{"project_id":"p","task":"\u00a0"}`, 400},
		{"null project", `{"project_id":null,"task":"work"}`, 400},
		{"null optional", `{"project_id":"p","task":"work","client":null}`, 400},
		{"number optional", `{"project_id":"p","task":"work","idempotency_key":3}`, 400},
		{"unknown field", `{"project_id":"p","task":"work","mode":"legacy"}`, 400},
		{"case alias", `{"project_id":"p","task":"work","PROJECT_ID":"other"}`, 400},
		{"duplicate field", `{"project_id":"p","project_\u0069d":"other","task":"work"}`, 400},
		{"invalid utf8", "{\"project_id\":\"p\",\"task\":\"\xff\"}", 400},
		{"unpaired surrogate", `{"project_id":"p","task":"\ud800"}`, 400},
		{"trailing value", `{"project_id":"p","task":"work"} {}`, 400},
		{"array", `[]`, 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := memoryPost(f.mux, protectedRunPath, "", tc.body, nil)
			if response.Code != tc.code {
				t.Fatalf("status %d, want %d: %s", response.Code, tc.code, response.Body.String())
			}
			if tc.code == 503 && response.Body.String() != "{\"error\":\"protected execution is unavailable\"}\n" {
				t.Fatalf("unexpected refusal %s", response.Body.String())
			}
		})
	}
	if after := memoryState(t, f.s); !bytes.Equal(before, after) {
		t.Fatal("protected request changed service state")
	}
	if after, err := json.Marshal(f.s.credentials); err != nil || !bytes.Equal(credentials, after) {
		t.Fatalf("protected request changed credentials or receipts: %v", err)
	}
	if f.launch.launches.Load() != 0 {
		t.Fatal("protected request launched a worker")
	}
}

func TestProtectedRunMemoryAdmissionBeforeBody(t *testing.T) {
	f := newMemoryDelegationFixture()
	for _, tc := range []struct {
		name   string
		header http.Header
		status int
	}{
		{"worker", http.Header{"Authorization": {"Bearer memory-parent-token"}}, 403},
		{"empty authorization", http.Header{"Authorization": {""}}, 403},
		{"duplicate authorization", http.Header{"Authorization": {"Bearer a", "Bearer b"}}, 403},
		{"coalesced authorization", http.Header{"Authorization": {"Bearer a, Bearer b"}}, 403},
		{"noncanonical authorization", http.Header{"aUtHoRiZaTiOn": {"Bearer a"}}, 403},
		{"empty noncanonical authorization", http.Header{"authorization": nil}, 403},
		{"canonical and noncanonical authorization", http.Header{"Authorization": {"Bearer a"}, "authorization": {"Bearer b"}}, 403},
		{"device", http.Header{deviceHeader: {"peer"}}, 403},
		{"noncanonical device", http.Header{"agent-commander-device": {"peer"}}, 403},
		{"retry header", http.Header{"Idempotency-Key": {"key"}}, 400},
		{"empty retry header", http.Header{"Idempotency-Key": nil}, 400},
		{"noncanonical retry header", http.Header{"idempotency-key": {"key"}}, 400},
		{"credential wins over retry", http.Header{"authorization": {"Bearer a"}, "Idempotency-Key": {"key"}}, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &memoryReadProbe{}
			req := httptest.NewRequest(http.MethodPost, protectedRunPath, probe)
			req.Header = tc.header
			response := httptest.NewRecorder()
			f.mux.ServeHTTP(response, req)
			if response.Code != tc.status || probe.read {
				t.Fatalf("status %d, want %d; body read %v", response.Code, tc.status, probe.read)
			}
		})
	}
	// The actual hosted gateway has no forwarding entry for this route.
	probe := &memoryReadProbe{}
	response := httptest.NewRecorder()
	(&hosted.Gateway{}).Handler(f.mux).ServeHTTP(response, httptest.NewRequest(http.MethodPost, protectedRunPath, probe))
	if response.Code != http.StatusNotFound || probe.read {
		t.Fatalf("hosted status %d, body read %v", response.Code, probe.read)
	}
	for _, route := range f.mux.registeredRoutes() {
		if route.Pattern == "POST "+protectedRunPath {
			if route.Hosted || len(route.Classes) != 1 || route.Classes[0] != ClassOwner || admit(ownerOnly, route.Hosted, false, true, false) == nil {
				t.Fatalf("unexpected route admission: %+v", route)
			}
			return
		}
	}
	t.Fatal("protected route not registered")
}

func TestProtectedRunMemoryLegacyReplayUnchanged(t *testing.T) {
	f := newMemoryDelegationFixture()
	// The existing v1 intent is captured after its worker-limit default.
	intent := struct {
		Project, Path, Task, Client string
		ProjectID                   string   `json:"project_id,omitempty"`
		WorkerLimit                 int      `json:"worker_limit"`
		Title                       string   `json:"title,omitempty"`
		TestCommand                 []string `json:"test_command,omitempty"`
	}{Path: "/memory/project", Task: "work", WorkerLimit: defaultWorkerLimit}
	encoded, err := json.Marshal(intent)
	if err != nil {
		t.Fatal(err)
	}
	f.s.credentials.Receipts[receiptKey("", "/v1/runs", "legacy-key")] = retryReceipt{Intent: digest(string(encoded)), Target: f.run.ID}
	body := `{"path":"/memory/project","task":"work"}`
	before := memoryPost(f.mux, "/v1/runs", "", body, []string{"legacy-key"})
	if before.Code != http.StatusOK {
		t.Fatalf("legacy replay: %d %s", before.Code, before.Body.String())
	}
	state := memoryState(t, f.s)
	credentials, _ := json.Marshal(f.s.credentials)
	refusal := memoryPost(f.mux, protectedRunPath, "", `{"project_id":"missing","task":"work","idempotency_key":"legacy-key"}`, nil)
	if refusal.Code != http.StatusServiceUnavailable {
		t.Fatalf("protected refusal: %d %s", refusal.Code, refusal.Body.String())
	}
	after := memoryPost(f.mux, "/v1/runs", "", body, []string{"legacy-key"})
	if after.Code != before.Code || !bytes.Equal(before.Body.Bytes(), after.Body.Bytes()) {
		t.Fatalf("legacy replay changed: %d %s", after.Code, after.Body.String())
	}
	if !bytes.Equal(state, memoryState(t, f.s)) || f.launch.launches.Load() != 0 {
		t.Fatal("request changed state or launched a worker")
	}
	if got, err := json.Marshal(f.s.credentials); err != nil || !bytes.Equal(credentials, got) {
		t.Fatalf("request changed credentials or receipts: %v", err)
	}
}

func TestProtectedRunMemoryHeaderChangeDuringBodyRead(t *testing.T) {
	f := newMemoryDelegationFixture()
	state := memoryState(t, f.s)
	credentials, err := json.Marshal(f.s.credentials)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		header http.Header
		status int
	}{
		{"canonical authorization", http.Header{"Authorization": {"Bearer invalid"}}, 401},
		{"noncanonical authorization", http.Header{"authorization": {"Bearer invalid"}}, 403},
		{"noncanonical device", http.Header{"agent-commander-device": {"peer"}}, 403},
		{"idempotency", http.Header{"Idempotency-Key": {"key"}}, 400},
		{"noncanonical idempotency", http.Header{"idempotency-key": nil}, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &memoryCallbackBody{reader: strings.NewReader(`{"project_id":"p","task":"work"}`)}
			req := httptest.NewRequest(http.MethodPost, protectedRunPath, body)
			body.onRead = func() {
				for key, value := range tc.header {
					req.Header[key] = value
				}
			}
			response := httptest.NewRecorder()
			f.mux.ServeHTTP(response, req)
			if response.Code != tc.status || body.onRead != nil {
				t.Fatalf("status %d, want %d; read callback remaining %v", response.Code, tc.status, body.onRead != nil)
			}
		})
	}
	if !bytes.Equal(state, memoryState(t, f.s)) || f.launch.launches.Load() != 0 {
		t.Fatal("header change altered state or launched a worker")
	}
	if got, err := json.Marshal(f.s.credentials); err != nil || !bytes.Equal(credentials, got) {
		t.Fatalf("header change altered credentials or receipts: %v", err)
	}
}

func TestProtectedRunMemoryUnreadableBody(t *testing.T) {
	f := newMemoryDelegationFixture()
	probe := &memoryReadProbe{}
	response := httptest.NewRecorder()
	f.mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost, protectedRunPath, probe))
	if !probe.read || response.Code != http.StatusBadRequest || f.launch.launches.Load() != 0 {
		t.Fatalf("unreadable body: status %d, read %v", response.Code, probe.read)
	}
	_, err := protectedRun(httptest.NewRequest(http.MethodPost, protectedRunPath, nil), "worker")
	var apiErr *apiError
	if !errors.As(err, &apiErr) || apiErr.code != http.StatusForbidden {
		t.Fatalf("direct worker result: %v", err)
	}
}
