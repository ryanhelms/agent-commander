//go:build darwin || linux

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// This fixture registers actual handlers but owns only synthetic in-memory
// state. Its sentinel path cannot be a directory, so unexpected persistence
// fails before creating a state file.
type memoryDelegationLauncher struct{ launches atomic.Int32 }

func (l *memoryDelegationLauncher) Launch(context.Context, LaunchSpec) error {
	l.launches.Add(1)
	return errors.New("unexpected launch")
}
func (*memoryDelegationLauncher) Stop(context.Context, string) error {
	return errors.New("unexpected stop")
}

type memoryDelegationFixture struct {
	s      *service
	mux    *routeMux
	run    *Run
	parent *Worker
	child  *Worker
	other  *Worker
	launch *memoryDelegationLauncher
}

func newMemoryDelegationFixture() memoryDelegationFixture {
	parent := &Worker{ID: "w-memory-parent", RunID: "r-memory", State: "working"}
	child := &Worker{ID: "w-memory-child", RunID: "r-memory", ParentID: parent.ID, State: "working"}
	run := &Run{ID: "r-memory", Status: "running", CoordinatorID: parent.ID, WorkerLimit: 10, Workers: []*Worker{parent, child}}
	other := &Worker{ID: "w-memory-other", RunID: "r-other", State: "working"}
	foreign := &Run{ID: "r-other", Status: "running", CoordinatorID: other.ID, WorkerLimit: 10, Workers: []*Worker{other}}
	launcher := &memoryDelegationLauncher{}
	s := newSectionTestService(launcher, run, foreign)
	s.path = "/dev/null/state.json"
	s.credentials.Tokens[digest("memory-parent-token")] = parent.ID
	s.credentials.Tokens[digest("memory-child-token")] = child.ID
	s.credentials.Tokens[digest("memory-other-token")] = other.ID
	mux := newRouteMux()
	s.registerAgentRoutes(mux, &operationRoutes{})
	return memoryDelegationFixture{s: s, mux: mux, run: run, parent: parent, child: child, other: other, launch: launcher}
}

func memoryState(t *testing.T, s *service) []byte {
	t.Helper()
	data, err := json.Marshal(s.state.document(false))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func memoryPost(mux *routeMux, path, token, body string, headers []string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for _, value := range headers {
		req.Header.Add("Idempotency-Key", value)
	}
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, req)
	return response
}

func TestProtectedDelegationMemoryRefusalAndLegacyReplay(t *testing.T) {
	f := newMemoryDelegationFixture()
	legacyPath := "/v1/runs/" + f.run.ID + "/workers"
	protectedPath := "/v1/runs/" + f.run.ID + "/delegations-v2"
	// Seed the exact pre-existing v1 receipt without issuing a v1 mutation.
	intent := struct {
		Name, Task string
		ParentID   string `json:"parent_id"`
		Client     string `json:"client,omitempty"`
		Host       string `json:"host,omitempty"`
		Kind       string `json:"kind,omitempty"`
	}{Name: "reviewer", Task: "read source", ParentID: f.parent.ID}
	encoded, err := json.Marshal(intent)
	if err != nil {
		t.Fatal(err)
	}
	f.s.credentials.Receipts[receiptKey(f.parent.ID, legacyPath, "memory-key")] = retryReceipt{Intent: digest(string(encoded)), Target: f.child.ID}
	legacyBody := `{"name":"reviewer","task":"read source"}`
	beforeReplay := memoryPost(f.mux, legacyPath, "memory-parent-token", legacyBody, []string{"memory-key"})
	if beforeReplay.Code != http.StatusOK {
		t.Fatalf("legacy replay: %d %s", beforeReplay.Code, beforeReplay.Body.String())
	}
	var replayed Worker
	if err := json.Unmarshal(beforeReplay.Body.Bytes(), &replayed); err != nil || replayed.ID != f.child.ID {
		t.Fatalf("legacy replay target: %+v %v", replayed, err)
	}
	before := memoryState(t, f.s)
	for _, token := range []string{"", "memory-parent-token"} {
		response := memoryPost(f.mux, protectedPath, token, `{"name":"protected","task":"work","kind":"coding","idempotency_key":"memory-key"}`, []string{"memory-key"})
		if response.Code != http.StatusServiceUnavailable || response.Body.String() != "{\"error\":\"protected execution is unavailable\"}\n" {
			t.Fatalf("protected refusal: %d %s", response.Code, response.Body.String())
		}
	}
	if after := memoryState(t, f.s); !bytes.Equal(before, after) {
		t.Fatal("protected request changed in-memory state")
	}
	afterReplay := memoryPost(f.mux, legacyPath, "memory-parent-token", legacyBody, []string{"memory-key"})
	if afterReplay.Code != http.StatusOK || !bytes.Equal(beforeReplay.Body.Bytes(), afterReplay.Body.Bytes()) {
		t.Fatalf("legacy replay changed: %d %s", afterReplay.Code, afterReplay.Body.String())
	}
	if after := memoryState(t, f.s); !bytes.Equal(before, after) {
		t.Fatal("replay changed in-memory state")
	}
	if f.launch.launches.Load() != 0 {
		t.Fatal("unexpected launcher call")
	}

	// Directly inspect the handler outcome too; a nonblocking channel check
	// alone could miss a future asynchronously dispatched callback.
	req := httptest.NewRequest(http.MethodPost, protectedPath, nil)
	req.SetPathValue("run", f.run.ID)
	req = req.WithContext(context.WithValue(req.Context(), bodyKey{}, []byte(`{"name":"n","task":"t"}`)))
	out, err := f.s.protectedDelegate(req, f.parent.ID)
	var apiErr *apiError
	if !errors.As(err, &apiErr) || apiErr.code != http.StatusServiceUnavailable || out.mutated || out.after != nil || out.commit != nil {
		t.Fatalf("unexpected protected outcome: %+v %v", out, err)
	}
}

func TestProtectedDelegationMemoryInputAndScope(t *testing.T) {
	f := newMemoryDelegationFixture()
	path := "/v1/runs/" + f.run.ID + "/delegations-v2"
	const prefix, suffix = `{"name":"n","task":"`, `"}`
	limitBody := prefix + strings.Repeat("x", (1<<20)-len(prefix)-len(suffix)) + suffix
	for _, tc := range []struct {
		name, path, token, body string
		headers                 []string
		status                  int
	}{
		{"valid owner", path, "", `{"name":"n","task":"t"}`, nil, 503},
		{"valid self", path, "memory-child-token", `{"name":"n","task":"t"}`, nil, 503},
		{"invalid bearer", path, "invalid-token", `{"name":"n","task":"t"}`, nil, 401},
		{"foreign actor", path, "memory-other-token", `{"name":"n","task":"t"}`, nil, 403},
		{"claimed sibling", path, "memory-child-token", `{"name":"n","task":"t","parent_id":"w-memory-parent"}`, nil, 403},
		{"missing owner run", "/v1/runs/missing/delegations-v2", "", `{"name":"n","task":"t"}`, nil, 404},
		{"missing worker run", "/v1/runs/missing/delegations-v2", "memory-parent-token", `{"name":"n","task":"t"}`, nil, 403},
		{"missing task", path, "memory-parent-token", `{"name":"n"}`, nil, 400},
		{"blank name", path, "memory-parent-token", `{"name":" ","task":"t"}`, nil, 400},
		{"unicode blank name", path, "memory-parent-token", `{"name":"\u2003","task":"t"}`, nil, 400},
		{"unicode blank task", path, "memory-parent-token", `{"name":"n","task":"\u00a0"}`, nil, 400},
		{"unknown field", path, "memory-parent-token", `{"name":"n","task":"t","other":"x"}`, nil, 400},
		{"duplicate key", path, "memory-parent-token", `{"name":"n","na\u006de":"x","task":"t"}`, nil, 400},
		{"invalid unicode", path, "memory-parent-token", `{"name":"\ud800","task":"t"}`, nil, 400},
		{"null field", path, "memory-parent-token", `{"name":"n","task":"t","host":null}`, nil, 400},
		{"invalid kind", path, "memory-parent-token", `{"name":"n","task":"t","kind":"Coding"}`, nil, 400},
		{"trailing data", path, "memory-parent-token", `{"name":"n","task":"t"}{}`, nil, 400},
		{"duplicate header", path, "memory-parent-token", `{"name":"n","task":"t"}`, []string{"one", "one"}, 400},
		{"duplicate empty headers", path, "memory-parent-token", `{"name":"n","task":"t"}`, []string{"", ""}, 400},
		{"conflicting headers", path, "memory-parent-token", `{"name":"n","task":"t"}`, []string{"one", "two"}, 400},
		{"combined header", path, "memory-parent-token", `{"name":"n","task":"t"}`, []string{"one,two"}, 400},
		{"header body mismatch", path, "memory-parent-token", `{"name":"n","task":"t","idempotency_key":"one"}`, []string{"two"}, 400},
		{"body comma key", path, "memory-parent-token", `{"name":"n","task":"t","idempotency_key":"one,two"}`, nil, 503},
		{"key byte limit", path, "memory-parent-token", `{"name":"n","task":"t","idempotency_key":"` + strings.Repeat("é", 128) + `"}`, nil, 503},
		{"key byte over limit", path, "memory-parent-token", `{"name":"n","task":"t","idempotency_key":"` + strings.Repeat("é", 129) + `"}`, nil, 400},
		{"body byte limit", path, "memory-parent-token", limitBody, nil, 503},
		{"body byte over limit", path, "memory-parent-token", prefix + strings.Repeat("x", (1<<20)-len(prefix)-len(suffix)+1) + suffix, nil, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := memoryState(t, f.s)
			response := memoryPost(f.mux, tc.path, tc.token, tc.body, tc.headers)
			if response.Code != tc.status {
				t.Fatalf("got %d, want %d: %s", response.Code, tc.status, response.Body.String())
			}
			if after := memoryState(t, f.s); !bytes.Equal(before, after) {
				t.Fatal("request changed in-memory state")
			}
		})
	}
	f.child.State = "stopped"
	before := memoryState(t, f.s)
	response := memoryPost(f.mux, path, "", `{"name":"n","task":"t","parent_id":"w-memory-child"}`, nil)
	if response.Code != http.StatusConflict {
		t.Fatalf("owner-selected stopped parent: %d %s", response.Code, response.Body.String())
	}
	if after := memoryState(t, f.s); !bytes.Equal(before, after) {
		t.Fatal("owner-selected stopped parent changed state")
	}
	f.child.State = "working"
	for _, state := range []string{"stopping", "stopped", "completed", "failed"} {
		f.parent.State = state
		before := memoryState(t, f.s)
		response := memoryPost(f.mux, path, "memory-parent-token", `{"name":"n","task":"t"}`, nil)
		if response.Code != http.StatusConflict {
			t.Fatalf("parent %s: %d %s", state, response.Code, response.Body.String())
		}
		if after := memoryState(t, f.s); !bytes.Equal(before, after) {
			t.Fatal("inactive parent request changed state")
		}
	}
	f.parent.State = "working"
	for _, status := range []string{"stopping", "stopped", "completed", "failed"} {
		f.run.Status = status
		before := memoryState(t, f.s)
		response := memoryPost(f.mux, path, "memory-parent-token", `{"name":"n","task":"t"}`, nil)
		if response.Code != http.StatusConflict {
			t.Fatalf("run %s: %d %s", status, response.Code, response.Body.String())
		}
		if after := memoryState(t, f.s); !bytes.Equal(before, after) {
			t.Fatal("inactive run request changed state")
		}
	}
	if f.launch.launches.Load() != 0 {
		t.Fatal("unexpected launcher call")
	}
}

type memoryReadProbe struct{ read bool }

func (p *memoryReadProbe) Read([]byte) (int, error) {
	p.read = true
	return 0, errors.New("body was read")
}

func TestProtectedDelegationMemoryDeniesBeforeBody(t *testing.T) {
	f := newMemoryDelegationFixture()
	var foreignResponse string
	for _, tc := range []struct {
		target, token string
		status        int
	}{
		{"r-other", "memory-parent-token", http.StatusForbidden},
		{"r-missing", "memory-parent-token", http.StatusForbidden},
		{"r-memory", "invalid-token", http.StatusUnauthorized},
	} {
		probe := &memoryReadProbe{}
		req := httptest.NewRequest(http.MethodPost, "/v1/runs/"+tc.target+"/delegations-v2", probe)
		req.Header.Set("Authorization", "Bearer "+tc.token)
		response := httptest.NewRecorder()
		f.mux.ServeHTTP(response, req)
		if response.Code != tc.status || probe.read {
			t.Fatalf("%s: status %d, read %v", tc.target, response.Code, probe.read)
		}
		if tc.token == "memory-parent-token" {
			if foreignResponse == "" {
				foreignResponse = response.Body.String()
			} else if response.Body.String() != foreignResponse {
				t.Fatal("foreign and missing runs returned different responses")
			}
		}
	}
}

type memoryCallbackBody struct {
	reader *strings.Reader
	onRead func()
}

func (b *memoryCallbackBody) Read(p []byte) (int, error) {
	if b.onRead != nil {
		callback := b.onRead
		b.onRead = nil
		callback()
	}
	return b.reader.Read(p)
}

func TestProtectedDelegationMemoryRevocationDuringBodyRead(t *testing.T) {
	f := newMemoryDelegationFixture()
	var afterRevocation []byte
	body := &memoryCallbackBody{reader: strings.NewReader(`{"name":"n","task":"t"}`)}
	body.onRead = func() {
		f.s.mu.Lock()
		delete(f.s.credentials.Tokens, digest("memory-parent-token"))
		f.s.mu.Unlock()
		afterRevocation = memoryState(t, f.s)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/runs/"+f.run.ID+"/delegations-v2", body)
	req.Header.Set("Authorization", "Bearer memory-parent-token")
	response := httptest.NewRecorder()
	f.mux.ServeHTTP(response, req)
	if afterRevocation == nil || response.Code != http.StatusUnauthorized {
		t.Fatalf("revocation: callback=%v status=%d body=%s", afterRevocation != nil, response.Code, response.Body.String())
	}
	if after := memoryState(t, f.s); !bytes.Equal(afterRevocation, after) {
		t.Fatal("request mutated state after revocation")
	}
	if f.launch.launches.Load() != 0 {
		t.Fatal("unexpected launcher call")
	}
}

func TestProtectedDelegationMemoryRejectsAmbiguousAuthorizationBeforeBody(t *testing.T) {
	f := newMemoryDelegationFixture()
	path := "/v1/runs/" + f.run.ID + "/delegations-v2"
	for _, tc := range []struct {
		name    string
		headers http.Header
	}{
		{"valid then invalid", http.Header{"Authorization": {"Bearer memory-parent-token", "Bearer invalid"}}},
		{"invalid then valid", http.Header{"Authorization": {"Bearer invalid", "Bearer memory-parent-token"}}},
		{"valid then empty", http.Header{"Authorization": {"Bearer memory-parent-token", ""}}},
		{"empty then valid", http.Header{"Authorization": {"", "Bearer memory-parent-token"}}},
		{"two valid", http.Header{"Authorization": {"Bearer memory-parent-token", "Bearer memory-parent-token"}}},
		{"two empty", http.Header{"Authorization": {"", ""}}},
		{"empty", http.Header{"Authorization": {""}}},
		{"present with no values", http.Header{"Authorization": nil}},
		{"comma combined", http.Header{"Authorization": {"Bearer memory-parent-token, Bearer invalid"}}},
		{"comma reversed", http.Header{"Authorization": {"Bearer invalid, Bearer memory-parent-token"}}},
		{"noncanonical", http.Header{"authorization": {"Bearer memory-parent-token"}}},
		{"canonical and noncanonical", http.Header{"Authorization": {"Bearer memory-parent-token"}, "authorization": {"Bearer invalid"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := memoryState(t, f.s)
			probe := &memoryReadProbe{}
			req := httptest.NewRequest(http.MethodPost, path, probe)
			req.Header = tc.headers.Clone()
			response := httptest.NewRecorder()
			f.mux.ServeHTTP(response, req)
			if response.Code != http.StatusUnauthorized || probe.read {
				t.Fatalf("authorization: status=%d body-read=%v", response.Code, probe.read)
			}
			if after := memoryState(t, f.s); !bytes.Equal(before, after) {
				t.Fatal("authorization refusal changed state")
			}
		})
	}
	if f.launch.launches.Load() != 0 {
		t.Fatal("ambiguous authorization launched a worker")
	}
}

func TestProtectedDelegationMemoryRechecksAuthorizationAfterBody(t *testing.T) {
	f := newMemoryDelegationFixture()
	body := &memoryCallbackBody{reader: strings.NewReader(`{"name":"n","task":"t"}`)}
	req := httptest.NewRequest(http.MethodPost, "/v1/runs/"+f.run.ID+"/delegations-v2", body)
	req.Header.Set("Authorization", "Bearer memory-parent-token")
	body.onRead = func() { req.Header.Add("Authorization", "Bearer invalid") }
	before := memoryState(t, f.s)
	response := httptest.NewRecorder()
	f.mux.ServeHTTP(response, req)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("changed authorization: status=%d body=%s", response.Code, response.Body.String())
	}
	if after := memoryState(t, f.s); !bytes.Equal(before, after) {
		t.Fatal("changed authorization mutated state")
	}
	if f.launch.launches.Load() != 0 {
		t.Fatal("changed authorization launched a worker")
	}
}

func TestProtectedDelegationMemoryBindsPreflightIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, initial, replacement string
	}{
		{"worker header deleted", "memory-parent-token", ""},
		{"owner becomes worker", "", "memory-parent-token"},
		{"different worker", "memory-parent-token", "memory-child-token"},
		{"different credential same worker", "memory-parent-token", "memory-parent-other-token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMemoryDelegationFixture()
			f.s.credentials.Tokens[digest("memory-parent-other-token")] = f.parent.ID
			body := &memoryCallbackBody{reader: strings.NewReader(`{"name":"n","task":"t"}`)}
			req := httptest.NewRequest(http.MethodPost, "/v1/runs/"+f.run.ID+"/delegations-v2", body)
			if tc.initial != "" {
				req.Header.Set("Authorization", "Bearer "+tc.initial)
			}
			body.onRead = func() {
				if tc.replacement == "" {
					req.Header.Del("Authorization")
				} else {
					req.Header.Set("Authorization", "Bearer "+tc.replacement)
				}
			}
			before := memoryState(t, f.s)
			response := httptest.NewRecorder()
			f.mux.ServeHTTP(response, req)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("changed identity: status=%d body=%s", response.Code, response.Body.String())
			}
			if after := memoryState(t, f.s); !bytes.Equal(before, after) {
				t.Fatal("changed identity mutated state")
			}
			if f.launch.launches.Load() != 0 {
				t.Fatal("changed identity launched a worker")
			}
		})
	}
}
