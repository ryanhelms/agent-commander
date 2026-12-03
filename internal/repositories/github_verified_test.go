package repositories

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agentcommander.network/hostkit/github"
)

type verifiedTestAuthority struct {
	evidence    CredentialEvidence
	token       string
	verifyCalls int
	acquireErr  error
}

func (a *verifiedTestAuthority) Acquire(_ context.Context, instance, locator string) (CredentialLease, error) {
	if a.acquireErr != nil {
		return CredentialLease{}, a.acquireErr
	}
	if instance != "public" || locator != "acme/widgets" {
		return CredentialLease{}, errors.New("incorrect selected instance or locator")
	}
	return CredentialLease{Token: a.token, Evidence: a.evidence}, nil
}
func (a *verifiedTestAuthority) Verify(_ context.Context, instance, locator string, evidence CredentialEvidence) error {
	a.verifyCalls++
	if instance != "public" || locator != "acme/widgets" || a.evidence != evidence {
		return errors.New("credential changed")
	}
	return nil
}

type verifiedClientFunc func(context.Context, string, string) (github.RepositoryIdentity, error)

func (f verifiedClientFunc) ResolveRepository(ctx context.Context, token, locator string) (github.RepositoryIdentity, error) {
	return f(ctx, token, locator)
}

type dualVerifiedClient struct {
	account    func(context.Context, string) (string, error)
	repository func(context.Context, string, string) (github.RepositoryIdentity, error)
}

func (c dualVerifiedClient) ResolveAccount(ctx context.Context, token string) (string, error) {
	return c.account(ctx, token)
}
func (c dualVerifiedClient) ResolveRepository(ctx context.Context, token, locator string) (github.RepositoryIdentity, error) {
	return c.repository(ctx, token, locator)
}
func (f verifiedClientFunc) ResolveAccount(context.Context, string) (string, error) {
	return "7342", nil
}

func freshTestToken(t *testing.T) string {
	t.Helper()
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		t.Fatal("could not generate test credential")
	}
	return hex.EncodeToString(token[:])
}

func verifiedGit(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("/usr/bin/git", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git fixture failed: %v: %s", err, output)
	}
}

func verifiedCheckout(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "checkout")
	verifiedGit(t, "init", "-q", path)
	verifiedGit(t, "-C", path, "remote", "add", "origin", "git@github.com:Acme/Widgets.git")
	return path
}

func newTestVerified(t *testing.T, client verifiedClientFunc) (*VerifiedGitHub, *verifiedTestAuthority) {
	t.Helper()
	a := &verifiedTestAuthority{token: freshTestToken(t), evidence: CredentialEvidence{AccountID: "7342", CredentialID: "credential-private", Revision: "revision-1"}}
	checked := dualVerifiedClient{
		account: func(_ context.Context, token string) (string, error) {
			if token != a.token {
				return "", errors.New("unexpected credential")
			}
			return "7342", nil
		},
		repository: func(ctx context.Context, token, locator string) (github.RepositoryIdentity, error) {
			if token != a.token {
				return github.RepositoryIdentity{}, errors.New("unexpected credential")
			}
			return client(ctx, token, locator)
		},
	}
	g, err := newVerifiedGitHub("public", a, checked)
	if err != nil {
		t.Fatal(err)
	}
	return g, a
}

func successfulProvider(_ context.Context, _ string, locator string) (github.RepositoryIdentity, error) {
	if locator != "acme/widgets" {
		return github.RepositoryIdentity{}, errors.New("unexpected provider call")
	}
	return github.RepositoryIdentity{ID: "1234", CanonicalName: "Acme/Widgets"}, nil
}

func TestVerifiedGitHubResolvesActualCheckoutAndRedactsEvidence(t *testing.T) {
	path := verifiedCheckout(t)
	g, authority := newTestVerified(t, successfulProvider)
	result, err := g.ResolveCheckout(context.Background(), "public", path)
	if err != nil {
		t.Fatal(err)
	}
	if authority.verifyCalls != 2 || result.Resolution.Identity.RepositoryID != "1234" || result.Checkout.Path != path || result.Credential != authority.evidence {
		t.Fatalf("unexpected result %+v", result.Resolution)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{authority.token, "7342", "credential-private", path} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("private evidence was serialized")
		}
	}
}

func TestVerifiedGitHubRejectsOriginAndCheckoutReplacementDuringLookup(t *testing.T) {
	for _, change := range []string{"origin", "replace"} {
		t.Run(change, func(t *testing.T) {
			path := verifiedCheckout(t)
			g, _ := newTestVerified(t, func(ctx context.Context, token, locator string) (github.RepositoryIdentity, error) {
				if change == "origin" {
					verifiedGit(t, "-C", path, "remote", "set-url", "origin", "https://github.com/acme/other")
				} else {
					if err := os.Rename(path, path+"-old"); err != nil {
						t.Fatal(err)
					}
					verifiedGit(t, "init", "-q", path)
					verifiedGit(t, "-C", path, "remote", "add", "origin", "https://github.com/Acme/Widgets")
				}
				return successfulProvider(ctx, token, locator)
			})
			if _, err := g.ResolveCheckout(context.Background(), "public", path); !errors.Is(err, ErrCheckoutChanged) {
				t.Fatalf("expected checkout change, got %v", err)
			}
		})
	}
}

func TestVerifiedGitHubRejectsChangedCredentialAndInvalidIdentity(t *testing.T) {
	path := verifiedCheckout(t)
	var authority *verifiedTestAuthority
	g, a := newTestVerified(t, func(ctx context.Context, token, locator string) (github.RepositoryIdentity, error) {
		authority.evidence.Revision = "revision-2"
		return successfulProvider(ctx, token, locator)
	})
	authority = a
	if _, err := g.ResolveCheckout(context.Background(), "public", path); !errors.Is(err, ErrCredentialChanged) {
		t.Fatalf("expected credential change, got %v", err)
	}
	g, _ = newTestVerified(t, func(context.Context, string, string) (github.RepositoryIdentity, error) {
		return github.RepositoryIdentity{ID: "1234", CanonicalName: "other/repo"}, nil
	})
	if _, err := g.ResolveCheckout(context.Background(), "public", path); !errors.Is(err, ErrProviderIdentity) {
		t.Fatalf("expected invalid provider identity, got %v", err)
	}
	g, _ = newTestVerified(t, func(context.Context, string, string) (github.RepositoryIdentity, error) {
		return github.RepositoryIdentity{ID: "1234", CanonicalName: "Acme/Widgetſ"}, nil
	})
	if _, err := g.ResolveCheckout(context.Background(), "public", path); !errors.Is(err, ErrProviderIdentity) {
		t.Fatalf("expected rejection of non-ASCII provider locator, got %v", err)
	}
}

func TestVerifiedGitHubRejectsUnsafeInputsBeforeProvider(t *testing.T) {
	path := verifiedCheckout(t)
	called := false
	g, authority := newTestVerified(t, func(context.Context, string, string) (github.RepositoryIdentity, error) {
		called = true
		return github.RepositoryIdentity{}, nil
	})
	if _, err := g.ResolveCheckout(context.Background(), "other", path); !errors.Is(err, ErrInvalidInstance) {
		t.Fatal(err)
	}
	verifiedGit(t, "-C", path, "remote", "set-url", "origin", "https://secret@github.com/acme/widgets")
	if _, err := g.ResolveCheckout(context.Background(), "public", path); err == nil {
		t.Fatal("accepted credential-bearing origin")
	}
	if called || authority.verifyCalls != 0 {
		t.Fatal("unsafe input reached provider")
	}
	var nilAuthority *verifiedTestAuthority
	if _, err := newVerifiedGitHub("public", nilAuthority, verifiedClientFunc(successfulProvider)); !errors.Is(err, ErrInvalidInstance) {
		t.Fatalf("accepted nil authority: %v", err)
	}
}

func TestVerifiedGitHubDoesNotExposeAuthorityOrProviderErrors(t *testing.T) {
	path := verifiedCheckout(t)
	g, authority := newTestVerified(t, func(_ context.Context, token, _ string) (github.RepositoryIdentity, error) {
		return github.RepositoryIdentity{}, errors.New(token + " upstream detail")
	})
	_, err := g.ResolveCheckout(context.Background(), "public", path)
	if !errors.Is(err, github.ErrUnavailable) || strings.Contains(err.Error(), authority.token) {
		t.Fatal("unexpected provider error or disclosed credential")
	}
	authority.acquireErr = errors.New(authority.token + " credential detail")
	_, err = g.ResolveCheckout(context.Background(), "public", path)
	if !errors.Is(err, ErrCredentialsUnavailable) || strings.Contains(err.Error(), authority.token) {
		t.Fatal("unexpected authority error or disclosed credential")
	}
}

func TestVerifiedGitHubCancellationPreventsAndAbortsProviderCalls(t *testing.T) {
	path := verifiedCheckout(t)
	called := false
	g, _ := newTestVerified(t, func(context.Context, string, string) (github.RepositoryIdentity, error) {
		called = true
		return github.RepositoryIdentity{}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := g.ResolveCheckout(ctx, "public", path); !errors.Is(err, context.Canceled) || called {
		t.Fatalf("canceled resolution: %v, provider called %v", err, called)
	}
	ctx, cancel = context.WithCancel(context.Background())
	g, _ = newTestVerified(t, func(context.Context, string, string) (github.RepositoryIdentity, error) {
		cancel()
		return github.RepositoryIdentity{ID: "1234", CanonicalName: "acme/widgets"}, nil
	})
	if _, err := g.ResolveCheckout(ctx, "public", path); !errors.Is(err, context.Canceled) {
		t.Fatalf("provider cancellation: %v", err)
	}
}

func TestVerifiedGitHubBindsActualAccountBeforeAndAfterProvider(t *testing.T) {
	path := verifiedCheckout(t)
	for _, tc := range []struct {
		name            string
		ids             []string
		accountErr      error
		want            error
		repositoryCalls int
	}{
		{"wrong initial account", []string{"999"}, nil, ErrCredentialChanged, 0},
		{"account changes after lookup", []string{"7342", "999"}, nil, ErrCredentialChanged, 1},
		{"revoked account", nil, github.ErrDenied, ErrCredentialChanged, 0},
		{"provider unavailable", nil, github.ErrUnavailable, github.ErrUnavailable, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, repositoryCalls := 0, 0
			authority := &verifiedTestAuthority{token: freshTestToken(t), evidence: CredentialEvidence{AccountID: "7342", CredentialID: "credential-private", Revision: "revision-1"}}
			client := dualVerifiedClient{
				account: func(_ context.Context, token string) (string, error) {
					if token != authority.token {
						return "", errors.New("unexpected credential")
					}
					if tc.accountErr != nil {
						if errors.Is(tc.accountErr, github.ErrUnavailable) {
							return "", errors.New(token + " private provider detail")
						}
						return "", tc.accountErr
					}
					id := tc.ids[calls]
					calls++
					return id, nil
				},
				repository: func(ctx context.Context, token, locator string) (github.RepositoryIdentity, error) {
					repositoryCalls++
					if token != authority.token {
						return github.RepositoryIdentity{}, errors.New("unexpected credential")
					}
					return successfulProvider(ctx, token, locator)
				},
			}
			resolver, err := newVerifiedGitHub("public", authority, client)
			if err != nil {
				t.Fatal(err)
			}
			_, err = resolver.ResolveCheckout(context.Background(), "public", path)
			if !errors.Is(err, tc.want) || repositoryCalls != tc.repositoryCalls || strings.Contains(err.Error(), authority.token) {
				t.Fatalf("unexpected account result or disclosed credential, repository calls %d", repositoryCalls)
			}
		})
	}
}
