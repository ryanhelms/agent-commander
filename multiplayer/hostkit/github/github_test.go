package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseOrigin(t *testing.T) {
	for origin, want := range map[string]string{
		"https://github.com/Studio/Example.git": "studio/example",
		"git@github.com:Studio/Example.git":     "studio/example",
	} {
		got, err := ParseOrigin(origin)
		if err != nil || got != want {
			t.Fatalf("%q: %q, %v", origin, got, err)
		}
	}
	for _, origin := range []string{"https://user:secret@github.com/a/b", "https://github.com/a/b?token=secret", "https://github.com/a/../b", "https://github.com.evil/a/b", "http://github.com/a/b", "file:///a/b"} {
		if _, err := ParseOrigin(origin); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted unsafe origin %q", origin)
		}
	}
}

func TestResolveRepository(t *testing.T) {
	var body = `{"id":123456,"full_name":"Studio/Example"}`
	var seen int
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen++
		if r.Method != "GET" || r.URL.Path != "/repos/studio/example" || r.Header.Get("Authorization") != "Bearer selected-token" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		fmt.Fprint(w, body)
	}))
	defer s.Close()
	client, err := NewLoopbackFixture(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ResolveRepository(context.Background(), "selected-token", "studio/example")
	if err != nil || got.ID != "123456" || got.CanonicalName != "Studio/Example" {
		t.Fatalf("%+v: %v", got, err)
	}
	for _, value := range []string{`{"id":0,"full_name":"studio/example"}`, `{"id":1,"ID":2,"full_name":"studio/example"}`, `{"id":1,"id":2,"full_name":"studio/example"}`, `{"id":1,"full_name":"other/example"}`, `{"id":"oops","full_name":"studio/example"}`, strings.Repeat("a", (1<<20)+1)} {
		body = value
		if _, err := client.ResolveRepository(context.Background(), "selected-token", "studio/example"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("accepted response %q: %v", value[:min(len(value), 100)], err)
		}
	}
	before := seen
	if _, err := client.ResolveRepository(context.Background(), "selected-token", "../bad"); !errors.Is(err, ErrInvalid) || seen != before {
		t.Fatal("invalid locator sent to provider")
	}
}

func TestResolveAccountUsesDedicatedAuthenticatedEndpoint(t *testing.T) {
	body := `{"id":2345,"login":"private-account"}`
	requests := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Method != http.MethodGet || r.URL.Path != "/user" || r.Header.Get("Authorization") != "Bearer selected-token" {
			t.Error("unexpected account lookup request")
		}
		fmt.Fprint(w, body)
	}))
	defer s.Close()
	client, err := NewLoopbackFixture(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	id, err := client.ResolveAccount(context.Background(), "selected-token")
	if err != nil || id != "2345" {
		t.Fatalf("account ID %q: %v", id, err)
	}
	for _, invalid := range []string{`{"id":0}`, `{"id":1,"ID":2}`, `{"id":1,"\u0069d":2}`, `{"id":"1"}`, `{"id":1} {}`} {
		body = invalid
		if _, err := client.ResolveAccount(context.Background(), "selected-token"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("invalid account response accepted: %v", err)
		}
	}
	before := requests
	if _, err := client.Request(context.Background(), "selected-token", http.MethodGet, "/user", nil); !errors.Is(err, ErrInvalid) || requests != before {
		t.Fatal("generic request accepted account endpoint")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.ResolveAccount(ctx, "selected-token"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled account request: %v", err)
	}
}

func TestRequestDoesNotFollowRedirectAndDistinguishesWrites(t *testing.T) {
	var redirected bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected = true }))
	defer target.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/a/b/redirect" {
			http.Redirect(w, r, target.URL, http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer s.Close()
	client, err := NewLoopbackFixture(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Request(context.Background(), "token", "GET", "/repos/a/b/redirect", nil); !errors.Is(err, ErrDenied) || redirected {
		t.Fatalf("redirect: %v", err)
	}
	if _, err = client.Request(context.Background(), "token", "POST", "/repos/a/b/issues", nil); !errors.Is(err, ErrUncertain) {
		t.Fatalf("write: %v", err)
	}
	for _, base := range []string{"http://example.com:80", "http://localhost:1234", "http://127.0.0.1:1234/path", "https://127.0.0.1:1234", "http://user:password@127.0.0.1:1234"} {
		if _, err := NewLoopbackFixture(base); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted %q", base)
		}
	}
}

func TestResolveRepositoryStatusClassificationPreservesLegacyRequests(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		header string
		want   error
	}{
		{"forbidden", http.StatusForbidden, "", ErrDenied},
		{"rate limited", http.StatusTooManyRequests, "", ErrRateLimited},
		{"forbidden rate limit", http.StatusForbidden, "remaining", ErrRateLimited},
		{"forbidden retry", http.StatusForbidden, "retry", ErrRateLimited},
		{"server error", http.StatusBadGateway, "", ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.header == "remaining" {
					w.Header().Set("X-RateLimit-Remaining", "0")
				}
				if tc.header == "retry" {
					w.Header().Set("Retry-After", "30")
				}
				w.WriteHeader(tc.status)
			}))
			defer s.Close()
			client, err := NewLoopbackFixture(s.URL)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = client.ResolveRepository(context.Background(), "token", "a/b"); !errors.Is(err, tc.want) {
				t.Fatalf("resolver: %v, want %v", err, tc.want)
			}
			if _, err = client.Request(context.Background(), "token", http.MethodGet, "/repos/a/b", nil); !errors.Is(err, ErrDenied) {
				t.Fatalf("legacy read changed: %v", err)
			}
		})
	}
}

func TestResolveRepositoryCancellationInFlight(t *testing.T) {
	started := make(chan struct{}, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
	}))
	defer s.Close()
	client, err := NewLoopbackFixture(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { _, err := client.ResolveRepository(ctx, "token", "a/b"); result <- err }()
	<-started
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("resolver cancellation: %v", err)
	}

	legacyCtx, legacyCancel := context.WithCancel(context.Background())
	go func() { _, err := client.Request(legacyCtx, "token", http.MethodGet, "/repos/a/b", nil); result <- err }()
	<-started
	legacyCancel()
	if err := <-result; !errors.Is(err, ErrUnavailable) {
		t.Fatalf("legacy cancellation changed: %v", err)
	}
}

func TestResolveRepositoryCancellationDuringResponseBody(t *testing.T) {
	started := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":`)
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	}))
	defer s.Close()
	client, err := NewLoopbackFixture(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { _, err := client.ResolveRepository(ctx, "token", "a/b"); result <- err }()
	<-started
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("body cancellation: %v", err)
	}
}
