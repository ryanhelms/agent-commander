package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/hosted"
	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

func TestRunStartWrapperPreservesBytesMemory(t *testing.T) {
	raw := []byte(" \n{ \"task\" : \"Plan-\\uFFFD\", \"path\":\"/synthetic/é\" }\t")
	calls := 0
	handler := validatedRunStart(func(w http.ResponseWriter, r *http.Request) {
		calls++
		got, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(got, raw) {
			t.Errorf("wrapper changed request bytes: %q, %v", got, err)
		}
	})
	r := httptest.NewRequest(http.MethodPost, "/v1/runs", bytes.NewReader(raw))
	w := httptest.NewRecorder()
	handler(w, r)
	if calls != 1 || w.Code != http.StatusOK {
		t.Fatalf("handler calls = %d, status = %d", calls, w.Code)
	}
}

// Requests go through the registered owner route. A deliberately mismatched
// preparation makes an unexpected launch attempt fail without filesystem work.
func TestRunStartInputMemory(t *testing.T) {
	s := newSectionTestService(nil)
	s.path = "/dev/null/state.json"
	s.agentsState().Projects = []*Project{{ID: "p-selected", Name: "Selected", Path: "/synthetic/project"}}
	mux := newRouteMux()
	s.registerAgentRoutes(mux, &operationRoutes{})
	before, err := json.Marshal(s.state.document(false))
	if err != nil {
		t.Fatal(err)
	}
	post := func(raw []byte) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/v1/runs", bytes.NewReader(raw))
		r = r.WithContext(context.WithValue(r.Context(), launchCheckKey{}, launchPreparation{input: launchPrerequisites{client: "never", path: "/never"}}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	const canary = "synthetic-input-do-not-reflect"
	cases := []struct {
		name string
		body []byte
	}{
		{"invalid utf8", append([]byte(`{"path":"/synthetic/`+canary), 0xff, '"', ',', '"', 't', 'a', 's', 'k', '"', ':', '"', 'x', '"', '}')},
		{"unpaired surrogate", []byte(`{"path":"/synthetic/` + canary + `\ud800","task":"x"}`)},
		{"escaped duplicate", []byte(`{"path":"/synthetic/` + canary + `","\u0070ath":"/other","task":"x"}`)},
		{"duplicate ignored nested", []byte(`{"path":"/synthetic/` + canary + `","task":"x","extra":{"x":1,"x":2}}`)},
		{"invalid ignored unicode", []byte(`{"path":"/synthetic/` + canary + `","task":"x","extra":"\ud800"}`)},
		{"trailing value", []byte(`{"path":"/synthetic/` + canary + `","task":"x"} {}`)},
	}
	for _, field := range []string{"path", "task", "client", "project", "project_id", "worker_limit", "title", "test_command", "idempotency_key"} {
		value := `"` + canary + `"`
		if field == "worker_limit" {
			value = "1"
		}
		if field == "test_command" {
			value = `["x"]`
		}
		for _, alias := range []string{field, strings.ToUpper(field)} {
			cases = append(cases, struct {
				name string
				body []byte
			}{field + "/" + alias, []byte(fmt.Sprintf(`{"%s":%s,"%s":%s}`, field, value, alias, value))})
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := post(tc.body)
			if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), canary) || strings.Contains(w.Body.String(), "/other") {
				t.Fatalf("input was not rejected generically: status %d, body %s", w.Code, w.Body.String())
			}
			after, err := json.Marshal(s.state.document(false))
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("input changed state: %v", err)
			}
		})
	}
}

func TestRunStartReplayInputMemory(t *testing.T) {
	const path = "/synthetic/project"
	const task = "Plan-�"
	const key = "synthetic-replay"
	const body = `{"client":"claude","project_id":"p-selected","task":"Plan-�"}`
	s := newSectionTestService(nil)
	s.path = "/dev/null/state.json"
	s.agentsState().Projects = []*Project{{ID: "p-selected", Name: "Selected", Path: path}}
	seed := httptest.NewRequest(http.MethodPost, "/v1/runs", nil)
	seed.Header.Set("Idempotency-Key", key)
	ctx := context.WithValue(seed.Context(), bodyKey{}, []byte(body))
	ctx = context.WithValue(ctx, launchCheckKey{}, launchPreparation{input: launchPrerequisites{client: "claude", path: path}, projectPath: path})
	created, err := s.createRun(seed.WithContext(ctx), "")
	if err != nil || !created.mutated {
		t.Fatalf("seed: %v", err)
	}
	initial := created.body.(*Run)
	if initial.Task != task {
		t.Fatal("seed task changed")
	}
	before, err := json.Marshal(s.state.document(false))
	if err != nil {
		t.Fatal(err)
	}
	mux := newRouteMux()
	s.registerAgentRoutes(mux, &operationRoutes{})
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"legacy replay", body, http.StatusOK},
		{"exact size replay", body + strings.Repeat(" ", (1<<20)-len(body)), http.StatusOK},
		{"single aliases", `{"CLIENT":"claude","PROJECT_ID":"p-selected","TASK":"Plan-\ufffd"}`, http.StatusOK},
		{"case-distinct ignored", `{"client":"claude","project_id":"p-selected","task":"Plan-�","extra":{"Readme":1,"README":2}}`, http.StatusOK},
		{"changed intent", `{"client":"claude","project_id":"p-selected","task":"Changed"}`, http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/v1/runs", strings.NewReader(tc.body))
			r.Header.Set("Idempotency-Key", key)
			r = r.WithContext(context.WithValue(r.Context(), launchCheckKey{}, launchPreparation{input: launchPrerequisites{client: "never", path: "/never"}}))
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusOK {
				var got Run
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.ID != initial.ID || got.Task != task {
					t.Fatalf("replay changed: %+v, %v", got, err)
				}
			}
		})
	}
	after, err := json.Marshal(s.state.document(false))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("replay changed state: %v", err)
	}
}

func TestRunStartInvalidProjectPathsMemory(t *testing.T) {
	invalid := string([]byte{'/', 'b', 'a', 'd', 0xff})
	s := newSectionTestService(nil)
	s.path = "/dev/null/state.json"
	s.agentsState().Projects = []*Project{{ID: "p-invalid", Path: invalid, Name: "Invalid"}}
	s.agentsState().Runs = []*Run{{ID: "r-prior", ProjectID: "p-invalid"}}
	// Seed the exact typed pre-default intents a legacy handler would use.
	// Thus bypassing path validation would return an existing receipt.
	type runIntent struct {
		Project, Path, Task, Client string
		ProjectID                   string   `json:"project_id,omitempty"`
		WorkerLimit                 int      `json:"worker_limit"`
		Title                       string   `json:"title,omitempty"`
		TestCommand                 []string `json:"test_command,omitempty"`
	}
	for i, path := range []string{invalid, "/synthetic/valid"} {
		payload, err := json.Marshal(runIntent{Path: path, Task: "work", ProjectID: "p-invalid", WorkerLimit: defaultWorkerLimit})
		if err != nil {
			t.Fatal(err)
		}
		s.credentials.Receipts[receiptKey("", "/v1/runs", fmt.Sprintf("receipt-%d", i))] = retryReceipt{Intent: digest(string(payload)), Target: "r-prior"}
	}
	beforeReceipts, err := json.Marshal(s.credentials.Receipts)
	if err != nil {
		t.Fatal(err)
	}
	mux := newRouteMux()
	s.registerAgentRoutes(mux, &operationRoutes{})
	before, err := json.Marshal(s.state.document(false))
	if err != nil {
		t.Fatal(err)
	}
	for i, body := range []string{`{"project_id":"p-invalid","task":"work"}`, `{"project_id":"p-invalid","path":"/synthetic/valid","task":"work"}`} {
		req := httptest.NewRequest(http.MethodPost, "/v1/runs", strings.NewReader(body))
		req.Header.Set("Idempotency-Key", fmt.Sprintf("receipt-%d", i))
		if _, ok := s.runStartHookSubject(req, []byte(body)); ok {
			t.Fatal("invalid selected project was exposed to hook")
		}
		req = req.WithContext(context.WithValue(req.Context(), launchCheckKey{}, launchPreparation{input: launchPrerequisites{client: "never", path: "/never"}}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid stored path: %d, %s", w.Code, w.Body.String())
		}
	}
	raw := []byte(`{"path":"/synthetic/valid","task":"work"}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/runs", nil)
	ctx := context.WithValue(req.Context(), bodyKey{}, raw)
	ctx = context.WithValue(ctx, launchCheckKey{}, launchPreparation{input: launchPrerequisites{client: "claude", path: "/synthetic/valid"}, projectPath: invalid})
	_, err = s.createRun(req.WithContext(ctx), "")
	var apiErr *apiError
	if !errors.As(err, &apiErr) || apiErr.code != http.StatusBadRequest {
		t.Fatalf("invalid prepared path: %v", err)
	}
	after, err := json.Marshal(s.state.document(false))
	if err != nil || !bytes.Equal(before, after) || s.agentsState().Projects[0].Path != invalid {
		t.Fatalf("invalid path changed state: %v", err)
	}
	afterReceipts, err := json.Marshal(s.credentials.Receipts)
	if err != nil || !bytes.Equal(beforeReceipts, afterReceipts) {
		t.Fatalf("invalid path changed receipts: %v", err)
	}
}

func TestRunStartAdmissionMemory(t *testing.T) {
	s := newSectionTestService(nil)
	mux := newRouteMux()
	s.registerAgentRoutes(mux, &operationRoutes{})
	for _, tc := range []struct{ name, header, value string }{{"worker", "Authorization", "Bearer synthetic"}, {"device", deviceHeader, "synthetic"}} {
		t.Run(tc.name, func(t *testing.T) {
			body := &projectOpenUnreadableBody{}
			r := httptest.NewRequest(http.MethodPost, "/v1/runs", body)
			r.Header.Set(tc.header, tc.value)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden || body.read {
				t.Fatalf("admission: status %d read %v", w.Code, body.read)
			}
		})
	}
	body := &projectOpenUnreadableBody{}
	w := httptest.NewRecorder()
	(&hosted.Gateway{}).Handler(mux).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/runs", body))
	if w.Code != http.StatusNotFound || body.read {
		t.Fatalf("hosted: status %d read %v", w.Code, body.read)
	}
}

// The active hook's binding mutex is held while the malformed request runs.
// An input guard outside the hook returns without entering the hook binding.
// On failure the binding is cleared before unlocking, so no plugin runs.
func TestRunStartMalformedBeforeActiveHookMemory(t *testing.T) {
	s := newSectionTestService(nil)
	entry := pluginapi.HookEntry{ID: "synthetic.hook", Operation: hookRunStart, Mode: pluginapi.HookEntryModeVeto}
	b := &toolBinding{host: &plugins.Host{}, current: &toolGeneration{plugins: &plugins.Set{Records: []plugins.Record{{ID: "synthetic", Command: []string{"not-executed"}, Contributes: &pluginapi.ManifestV2Contributes{HooksOperations: []pluginapi.HookEntry{entry}}, Consent: &plugins.Consent{Capabilities: []plugins.ConsentItem{{Kind: plugins.ConsentVeto, Value: string(hookRunStart)}}}}}}}}
	s.hooks = newHookRunner(s, "/dev/null/not-a-directory", b)
	if !s.hooks.active(hookRunStart) {
		t.Fatal("synthetic hook is not active")
	}
	mux := newRouteMux()
	s.registerAgentRoutes(mux, &operationRoutes{})
	b.mu.Lock()
	done := make(chan int, 1)
	go func() {
		r := httptest.NewRequest(http.MethodPost, "/v1/runs", strings.NewReader(`{"path":"/a","PATH":"/b","task":"x"}`))
		r = r.WithContext(context.WithValue(r.Context(), launchCheckKey{}, launchPreparation{input: launchPrerequisites{client: "never", path: "/never"}}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		done <- w.Code
	}()
	select {
	case code := <-done:
		b.mu.Unlock()
		if code != http.StatusBadRequest {
			t.Fatalf("status %d", code)
		}
	case <-time.After(3 * time.Second):
		b.current = nil
		b.mu.Unlock()
		<-done
		t.Fatal("malformed request reached active hook binding")
	}
}

// The locked reload mutex detects tool synchronization without invoking it.
// The fallback binding points at a non-directory and has an unchanged empty
// signature, so a regression can be released without a plugin or file write.
func TestRunStartRawFailuresBeforeToolSyncMemory(t *testing.T) {
	for _, tc := range []struct {
		name string
		body func() *http.Request
	}{
		{"ambiguous", func() *http.Request {
			return httptest.NewRequest(http.MethodPost, "/v1/runs", strings.NewReader(`{"path":"/a","PATH":"/b"}`))
		}},
		{"read failure", func() *http.Request {
			return httptest.NewRequest(http.MethodPost, "/v1/runs", &projectOpenUnreadableBody{})
		}},
		{"over limit", func() *http.Request {
			return httptest.NewRequest(http.MethodPost, "/v1/runs", strings.NewReader(strings.Repeat(" ", 1<<20)+"x"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSectionTestService(nil)
			b := &toolBinding{stateDir: "/dev/null/not-a-directory", signature: "-;"}
			s.tools = b
			mux := newRouteMux()
			s.registerAgentRoutes(mux, &operationRoutes{})
			b.reload.Lock()
			done := make(chan int, 1)
			go func() {
				r := tc.body()
				r = r.WithContext(context.WithValue(r.Context(), launchCheckKey{}, launchPreparation{input: launchPrerequisites{client: "never", path: "/never"}}))
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, r)
				done <- w.Code
			}()
			select {
			case code := <-done:
				b.reload.Unlock()
				if code != http.StatusBadRequest {
					t.Fatalf("status %d", code)
				}
			case <-time.After(3 * time.Second):
				b.reload.Unlock()
				<-done
				t.Fatal("invalid request reached tool synchronization")
			}
		})
	}
}
