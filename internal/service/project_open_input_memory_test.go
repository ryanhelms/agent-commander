package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agentcommander/internal/hosted"
)

// The real registered route and synthetic launch preparations are exercised
// entirely in memory. No directory is resolved and no state is persisted.
func TestProjectOpenInputMemory(t *testing.T) {
	const projectPath = "/synthetic/project-\ufffd"
	const canary = "synthetic-input-do-not-reflect"
	s := newSectionTestService(nil)
	s.agentsState().Projects = []*Project{{ID: "p-existing", Path: projectPath, Name: "Existing"}}
	mux := newRouteMux()
	s.registerAgentRoutes(mux, &operationRoutes{})
	before, err := json.Marshal(s.state.document(false))
	if err != nil {
		t.Fatal(err)
	}
	post := func(body []byte, prepared launchPreparation) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/v1/projects", bytes.NewReader(body))
		r = r.WithContext(context.WithValue(r.Context(), launchCheckKey{}, prepared))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}

	// A preparation that never matches any test input makes a missing guard
	// return a conflict instead of touching the filesystem or changing state.
	wrongPreparation := launchPreparation{input: launchPrerequisites{path: "/synthetic/never-matches", projectOnly: true}}
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"invalid utf8", append([]byte(`{"path":"/synthetic/`+canary), 0xff, '"', '}')},
		{"unpaired surrogate", []byte(`{"path":"/synthetic/` + canary + `\ud800"}`)},
		{"duplicate path", []byte(`{"path":"/synthetic/` + canary + `","path":"/other"}`)},
		{"escaped duplicate", []byte(`{"path":"/synthetic/` + canary + `","\u0070ath":"/other"}`)},
		{"case alias", []byte(`{"path":"/synthetic/` + canary + `","PATH":"/other"}`)},
		{"trailing object", []byte(`{"path":"/synthetic/` + canary + `"} {}`)},
		{"invalid ignored field", []byte(`{"path":"/synthetic/` + canary + `","extra":"\ud800"}`)},
		{"duplicate ignored field", []byte(`{"path":"/synthetic/` + canary + `","extra":{"x":1,"x":2}}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := post(tc.body, wrongPreparation)
			if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), canary) || strings.Contains(w.Body.String(), "/other") {
				t.Fatalf("invalid input was not rejected generically: status %d, body %s", w.Code, w.Body.String())
			}
			after, err := json.Marshal(s.state.document(false))
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("invalid input changed state: %v", err)
			}
		})
	}

	prepared := launchPreparation{input: launchPrerequisites{path: projectPath, projectOnly: true}, projectPath: projectPath}
	for _, tc := range []struct {
		name string
		body string
	}{
		{"valid replacement", `{"path":"/synthetic/project-\ufffd"}`},
		{"literal replacement", `{"path":"/synthetic/project-�"}`},
		{"single legacy alias", `{"PATH":"/synthetic/project-\ufffd"}`},
		{"case-distinct opaque fields", `{"path":"/synthetic/project-\ufffd","extra":{"Readme":1,"README":2}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := post([]byte(tc.body), prepared)
			var project Project
			if err := json.Unmarshal(w.Body.Bytes(), &project); w.Code != http.StatusOK || err != nil || project.ID != "p-existing" || project.Path != projectPath {
				t.Fatalf("existing project was not returned: status %d, body %s, error %v", w.Code, w.Body.String(), err)
			}
		})
	}
	if after, err := json.Marshal(s.state.document(false)); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("project reads changed state: %v", err)
	}
}

func TestProjectOpenResolvedPathInvalidMemory(t *testing.T) {
	s := newSectionTestService(nil)
	s.agentsState().Projects = []*Project{{ID: "p-existing", Path: "/synthetic/existing"}}
	before, err := json.Marshal(s.state.document(false))
	if err != nil {
		t.Fatal(err)
	}
	const inputPath = "/synthetic/valid"
	r := httptest.NewRequest(http.MethodPost, "/v1/projects", nil)
	ctx := context.WithValue(r.Context(), bodyKey{}, []byte(`{"path":"/synthetic/valid"}`))
	ctx = context.WithValue(ctx, launchCheckKey{}, launchPreparation{
		input:       launchPrerequisites{path: inputPath, projectOnly: true},
		projectPath: string([]byte{'/', 'x', 0xff}),
	})
	_, err = s.openProject(r.WithContext(ctx), "")
	var apiErr *apiError
	if !errors.As(err, &apiErr) || apiErr.code != http.StatusBadRequest {
		t.Fatalf("invalid resolved path was not rejected: %v", err)
	}
	if after, err := json.Marshal(s.state.document(false)); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("invalid resolved path changed state: %v", err)
	}
}

type projectOpenUnreadableBody struct{ read bool }

func (b *projectOpenUnreadableBody) Read([]byte) (int, error) {
	b.read = true
	return 0, errors.New("unexpected body read")
}

func TestProjectOpenAdmissionMemory(t *testing.T) {
	s := newSectionTestService(nil)
	mux := newRouteMux()
	s.registerAgentRoutes(mux, &operationRoutes{})
	for _, tc := range []struct {
		name, header, value string
	}{
		{"worker", "Authorization", "Bearer synthetic-worker"},
		{"device", deviceHeader, "synthetic-device"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &projectOpenUnreadableBody{}
			r := httptest.NewRequest(http.MethodPost, "/v1/projects", body)
			r.Header.Set(tc.header, tc.value)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden || body.read {
				t.Fatalf("non-owner reached project input: status %d, read %v", w.Code, body.read)
			}
		})
	}
	// The actual hosted gateway does not forward this owner-only route.
	body := &projectOpenUnreadableBody{}
	w := httptest.NewRecorder()
	(&hosted.Gateway{}).Handler(mux).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/projects", body))
	if w.Code != http.StatusNotFound || body.read {
		t.Fatalf("hosted request reached project input: status %d, read %v", w.Code, body.read)
	}
}
