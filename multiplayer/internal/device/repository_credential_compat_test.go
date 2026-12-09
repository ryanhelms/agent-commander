package device

import (
	"context"
	"testing"

	"agentcommander.network/hostkit/repocredentials"
	"agentcommander.network/pilot/internal/identity"
)

func TestResourceCredentialSelectorPreservesLegacySessionAndResourceScope(t *testing.T) {
	session := identity.Session{User: "owner"}
	a := &Agent{creds: credentials{Session: session, Tokens: map[string]string{repocredentials.LegacyKey("owner", "repository"): "fixture-token"}}}
	config := a.localConfig(session)
	token, err := config.GitHubToken(context.Background(), "repository", "issue.read")
	if err != nil || token != "fixture-token" {
		t.Fatal("existing scoped token was not selected")
	}
	if token, err := config.GitHubToken(context.Background(), "other", "issue.read"); err == nil || token != "" {
		t.Fatal("wrong resource received a token")
	}
	a.mu.Lock()
	a.creds.Session.User = "another-owner"
	a.mu.Unlock()
	if token, err := config.GitHubToken(context.Background(), "repository", "issue.read"); err == nil || token != "" {
		t.Fatal("changed session received a token")
	}
}
