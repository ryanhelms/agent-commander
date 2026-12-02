package service

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/harness"
)

func TestHarnessRoutesServeOnlyTheOwner(t *testing.T) {
	f := newFixture(t)
	worker := f.run()
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/v1/harnesses"}, {http.MethodGet, "/v1/harnesses/events"},
		{http.MethodPost, "/v1/harnesses/claude/check"}, {http.MethodPost, "/v1/harnesses/claude/login"},
		{http.MethodPost, "/v1/harnesses/claude/install"}, {http.MethodPut, "/v1/harnesses/claude/settings"},
	} {
		f.call(route.method, route.path, worker.Token, nil, http.StatusForbidden, "")
	}
}

func TestHarnessRoutesRejectUnknownHarnessAndBadSettings(t *testing.T) {
	f := newFixture(t)
	f.call(http.MethodPost, "/v1/harnesses/nope/check", "", nil, http.StatusNotFound, "")
	f.call(http.MethodPost, "/v1/harnesses/nope/login", "", nil, http.StatusNotFound, "")
	f.call(http.MethodPut, "/v1/harnesses/claude/settings", "", map[string]any{"default_model": "opus"}, http.StatusBadRequest, "")
	f.call(http.MethodPut, "/v1/harnesses/claude/settings", "", map[string]any{"enabled": true, "extra": 1}, http.StatusBadRequest, "")
}

func TestHarnessesStatusUsesVerifiedCatalogOnExistingOwnerRoutes(t *testing.T) {
	state, retain := serviceHarnessCatalogFixture(t)
	retain(1, []byte(`{"version":1,"revision":1,"harnesses":[{"id":"fixture","name":"Verified fixture","kind":"agent","group":"vendor","binaries":["fixture-not-installed"]}]}`))
	monitor, err := harness.NewMonitor(state, harness.Env{Home: t.TempDir(), Getenv: func(string) string { return "" }, Now: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(monitor.Close)
	routes := &harnessRoutes{}
	routes.once.Do(func() { routes.monitor = monitor })
	mux := newRouteMux()
	routes.register(mux)
	for _, path := range []string{"/v1/harnesses", "/v1/harnesses/fixture/check"} {
		method := http.MethodGet
		if strings.HasSuffix(path, "/check") {
			method = http.MethodPost
		}
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, httptest.NewRequestWithContext(t.Context(), method, path, nil))
		if res.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", path, res.Code, res.Body.String())
		}
		var got harnessList
		if method == http.MethodGet {
			err = json.Unmarshal(res.Body.Bytes(), &got)
		} else {
			var status harness.Status
			err = json.Unmarshal(res.Body.Bytes(), &status)
			got.Harnesses = []harness.Status{status}
		}
		if err != nil || len(got.Harnesses) != 1 || got.Harnesses[0].Name != "Verified fixture" || got.Harnesses[0].ID != "fixture" {
			t.Fatalf("%s returned unexpected status: %+v, %v", path, got, err)
		}
	}
	denied := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/harnesses", nil)
	request.Header.Set("Authorization", "Bearer fixture")
	mux.ServeHTTP(denied, request)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("non-owner catalog status was not rejected: %d", denied.Code)
	}
}

func serviceHarnessCatalogFixture(t *testing.T) (string, func(uint64, []byte)) {
	t.Helper()
	state := t.TempDir()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	key := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	const entryURL, signatureURL = "https://fixture.example.test/catalog", "https://fixture.example.test/signature"
	if err := harness.SetSignedCatalogSource(t.Context(), state, entryURL, signatureURL, key); err != nil {
		t.Fatal(err)
	}
	return state, func(revision uint64, raw []byte) {
		t.Helper()
		files := map[string]any{
			"harnesses-source.json": map[string]any{
				"entry_url": entryURL, "signature_url": signatureURL, "public_key": key,
				"receipt": harness.SignedCatalogReceipt{
					Revision: revision, CatalogSHA256: fmt.Sprintf("%x", sha256.Sum256(raw)),
					PublisherKeySHA256: fmt.Sprintf("%x", sha256.Sum256(der)),
				},
			},
			"harnesses-verified.json": map[string][]byte{"catalog": raw, "signature": ed25519.Sign(priv, raw)},
		}
		for name, record := range files {
			data, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(state, "catalog", name)
			if err := os.WriteFile(path+".fixture", data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path+".fixture", path); err != nil {
				t.Fatal(err)
			}
		}
	}
}

type harnessSSEFixtureWriter struct {
	*httptest.ResponseRecorder
	frames chan string
	ctx    context.Context
}

func (w harnessSSEFixtureWriter) Flush() {
	w.ResponseRecorder.Flush()
	frame := w.Body.String()
	w.Body.Reset()
	select {
	case w.frames <- frame:
	case <-w.ctx.Done():
	}
}

func TestHarnessesStreamKeepsRenamedCatalogIDThroughCredentialLapse(t *testing.T) {
	state, retain := serviceHarnessCatalogFixture(t)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "fixture"), nil, 0700); err != nil {
		t.Fatal(err)
	}
	document := func(revision uint64, name string) []byte {
		return fmt.Appendf(nil, `{"version":1,"revision":%d,"harnesses":[{"id":"fixture","name":%q,"kind":"agent","group":"vendor","binaries":["fixture"],"verified":true,"status":{"args":["status"],"parse":"exit"}}]}`, revision, name)
	}
	retain(1, document(1, "Before rename"))
	var lapsed atomic.Bool
	allowProbe := make(chan struct{})
	env := harness.Env{Home: home, SystemDirs: []string{home}, Getenv: func(string) string { return "" }, Now: time.Now,
		Run: func(ctx context.Context, _ string, _ []string, _ ...string) ([]byte, int, error) {
			if lapsed.Load() {
				select {
				case <-allowProbe:
					return nil, 1, nil
				case <-ctx.Done():
					return nil, -1, ctx.Err()
				}
			}
			return nil, 0, nil
		},
	}
	m, err := harness.NewMonitor(state, env)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	routes := &harnessRoutes{}
	routes.once.Do(func() { routes.monitor = m })
	mux := newRouteMux()
	routes.register(mux)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	writer := harnessSSEFixtureWriter{httptest.NewRecorder(), make(chan string, 8), ctx}
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		mux.ServeHTTP(writer, httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/harnesses/events", nil))
	}()
	next := func() harness.Status {
		t.Helper()
		select {
		case frame := <-writer.frames:
			var list harnessList
			data, ok := strings.CutPrefix(frame, "data: ")
			if !ok || json.Unmarshal([]byte(data), &list) != nil || len(list.Harnesses) != 1 || list.Harnesses[0].ID != "fixture" {
				t.Fatalf("retained ID was absent from service frame: %q", frame)
			}
			return list.Harnesses[0]
		case <-ctx.Done():
			t.Fatal("timed out waiting for harness SSE")
			return harness.Status{}
		}
	}
	if status := next(); status.Name != "Before rename" || status.Auth.State != harness.SignedIn {
		t.Fatalf("unexpected first frame: %+v", status)
	}
	lapsed.Store(true)
	retain(2, document(2, "After rename"))
	checked := make(chan error, 1)
	go func() { _, err := m.Check(ctx, "fixture"); checked <- err }()
	if status := next(); status.Name != "After rename" || status.Auth.State != harness.SignedIn {
		t.Fatalf("renamed frame lost its last auth observation: %+v", status)
	}
	close(allowProbe)
	if status := next(); status.Name != "After rename" || status.Auth.State != harness.SignedOut {
		t.Fatalf("credential lapse did not follow rename: %+v", status)
	}
	if err := <-checked; err != nil {
		t.Fatal(err)
	}
	cancel()
	<-closed
}
