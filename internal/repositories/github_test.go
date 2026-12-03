package repositories

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"agentcommander.network/hostkit/github"
)

func TestGitHubResolvesSelectedInstanceWithFreshCredentials(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/repos/acme/widgets" || r.Header.Get("Authorization") != "Bearer scoped-token" {
			t.Errorf("unexpected provider request: %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"id":12345,"full_name":"Acme/Widgets"}`)
	}))
	defer server.Close()
	client, err := github.NewLoopbackFixture(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	credentials := 0
	provider, err := newGitHub("public", func(_ context.Context, instance, locator string) (string, error) {
		credentials++
		if instance != "public" || locator != "acme/widgets" {
			t.Errorf("unexpected credential request: %s %s", instance, locator)
		}
		return "scoped-token", nil
	}, client)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := provider.Resolve(context.Background(), "public", "git@github.com:Acme/Widgets.git")
		if err != nil {
			t.Fatal(err)
		}
		if got.ContractVersion != 1 || got.Identity != (Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: "public", RepositoryID: "12345"}) || got.CanonicalLocator != "Acme/Widgets" {
			t.Fatalf("unexpected resolution: %+v", got)
		}
	}
	if requests != 2 || credentials != 2 {
		t.Fatalf("expected fresh lookup on each call, got %d requests and %d credential calls", requests, credentials)
	}
}

func TestGitHubResolvePropagatesInflightCancellation(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done() }))
	defer server.Close()
	client, err := github.NewLoopbackFixture(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := newGitHub("public", func(context.Context, string, string) (string, error) { return "token", nil }, client)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { _, err := provider.Resolve(ctx, "public", "https://github.com/acme/repo"); result <- err }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("provider request did not start")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("provider request did not cancel")
	}
}

func TestGitHubRejectsUnselectedInstanceAndUnsafeOriginsBeforeCredentials(t *testing.T) {
	calls := 0
	provider, err := NewGitHub("public", func(context.Context, string, string) (string, error) { calls++; return "token", nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ instance, origin string }{
		{"other", "https://github.com/acme/repo"},
		{"public", "https://token@github.com/acme/repo"},
		{"public", "https://example.com/acme/repo"},
		{"public", "/tmp/repo"},
	} {
		if _, err := provider.Resolve(context.Background(), tc.instance, tc.origin); err == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
	if calls != 0 {
		t.Fatal("credential source called for invalid request")
	}
}

func TestGitHubCredentialFailureDoesNotLeakDetails(t *testing.T) {
	provider, err := NewGitHub("public", func(context.Context, string, string) (string, error) {
		return "", errors.New("sensitive provider details")
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = provider.Resolve(context.Background(), "public", "https://github.com/acme/repo")
	if !errors.Is(err, ErrCredentialsUnavailable) {
		t.Fatalf("unexpected error: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = provider.Resolve(ctx, "public", "https://github.com/acme/repo")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
