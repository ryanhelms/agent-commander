package repositories

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"unicode"

	"agentcommander.network/hostkit/github"
	"agentcommander.network/hostkit/gitinspect"
	"agentcommander.network/hostkit/repocredentials"
)

var (
	ErrCheckoutChanged   = errors.New("repository checkout changed during resolution")
	ErrCredentialChanged = errors.New("repository credential authority changed during resolution")
	ErrProviderIdentity  = errors.New("repository provider returned an invalid identity")
)

// CredentialEvidence names a trusted credential selection and its current
// revision. The authority owns verification of these values and any provider
// capability; client-supplied names and paths must never establish them.
type CredentialEvidence = repocredentials.Evidence

// CredentialLease carries a short-lived token only between the authority and
// the provider adapter. It is never included in the resolution result.
type CredentialLease = repocredentials.Lease

// CredentialAuthority constructs a lease for the authenticated operation and
// verifies that its exact account, credential and capability revision remain
// current. The service must supply an authority bound to its independently
// authenticated principal, actor, operation and scope; an input locator or
// an unverified context value never grants authority by itself.
type CredentialAuthority = repocredentials.Authority

// VerifiedCheckoutResolution is provider and checkout evidence for the
// trusted service. Neither this result nor a successful provider lookup is an
// authorization decision. The service must recheck current authority, the
// checkout and provider credential binding at its atomic persistence point.
// Checkout and credential metadata must not be projected to unauthorized
// callers, so they are omitted from JSON.
type VerifiedCheckoutResolution struct {
	Resolution Resolution          `json:"resolution"`
	Checkout   gitinspect.Checkout `json:"-"`
	Credential CredentialEvidence  `json:"-"`
}

// VerifiedGitHub resolves an actual checkout through one selected public
// GitHub instance, with a service-owned credential authority. It requires a
// user credential accepted by GitHub's authenticated /user endpoint; app or
// installation credentials need a separate verified identity adapter.
type VerifiedGitHub struct {
	instanceID string
	authority  CredentialAuthority
	client     verifiedGitHubClient
}

type verifiedGitHubClient interface {
	githubClient
	ResolveAccount(context.Context, string) (string, error)
}

func NewVerifiedGitHub(instanceID string, authority CredentialAuthority) (*VerifiedGitHub, error) {
	return newVerifiedGitHub(instanceID, authority, github.New())
}

func newVerifiedGitHub(instanceID string, authority CredentialAuthority, client verifiedGitHubClient) (*VerifiedGitHub, error) {
	if !instanceIDPattern.MatchString(instanceID) || nilDependency(authority) || nilDependency(client) {
		return nil, ErrInvalidInstance
	}
	return &VerifiedGitHub{instanceID: instanceID, authority: authority, client: client}, nil
}

func nilDependency(value any) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}

func validCredentialEvidence(e CredentialEvidence) bool {
	valid := func(value string) bool {
		return value != "" && len(value) <= 256 && strings.TrimSpace(value) == value && !strings.ContainsFunc(value, unicode.IsControl)
	}
	account, err := strconv.ParseInt(e.AccountID, 10, 64)
	return err == nil && account > 0 && strconv.FormatInt(account, 10) == e.AccountID && valid(e.CredentialID) && valid(e.Revision)
}

func safeGitHubError(err error) error {
	for _, safe := range []error{context.Canceled, context.DeadlineExceeded, github.ErrInvalid, github.ErrDenied, github.ErrRateLimited, github.ErrUnavailable} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	return github.ErrUnavailable
}

func (g *VerifiedGitHub) verifyAccount(ctx context.Context, token string, evidence CredentialEvidence) error {
	account, err := g.client.ResolveAccount(ctx, token)
	if canceled := ctx.Err(); canceled != nil {
		return canceled
	}
	if err != nil {
		if errors.Is(err, github.ErrDenied) {
			return ErrCredentialChanged
		}
		return safeGitHubError(err)
	}
	if account != evidence.AccountID {
		return ErrCredentialChanged
	}
	return nil
}

// ResolveCheckout checks the local origin and filesystem identities before and
// after a provider lookup and rechecks the exact credential evidence. It does
// not persist, authorize a caller, prevent a later path race, or fence account
// changes during the subsequent service commit.
func (g *VerifiedGitHub) ResolveCheckout(ctx context.Context, instanceID, path string) (VerifiedCheckoutResolution, error) {
	var zero VerifiedCheckoutResolution
	if ctx == nil || g == nil || instanceID != g.instanceID {
		return zero, ErrInvalidInstance
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	checkout, err := gitinspect.InspectGitHub(ctx, path)
	if err != nil {
		if canceled := ctx.Err(); canceled != nil {
			return zero, canceled
		}
		return zero, err
	}
	lease, err := g.authority.Acquire(ctx, instanceID, checkout.Locator)
	if canceled := ctx.Err(); canceled != nil {
		return zero, canceled
	}
	if err != nil || lease.Token == "" || len(lease.Token) > 4096 || strings.ContainsAny(lease.Token, "\r\n\x00") || !validCredentialEvidence(lease.Evidence) {
		return zero, ErrCredentialsUnavailable
	}
	evidence := lease.Evidence
	if err := g.authority.Verify(ctx, instanceID, checkout.Locator, evidence); err != nil {
		if canceled := ctx.Err(); canceled != nil {
			return zero, canceled
		}
		return zero, ErrCredentialChanged
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if err := g.verifyAccount(ctx, lease.Token, evidence); err != nil {
		return zero, err
	}
	resolved, err := g.client.ResolveRepository(ctx, lease.Token, checkout.Locator)
	if canceled := ctx.Err(); canceled != nil {
		return zero, canceled
	}
	if err != nil {
		return zero, safeGitHubError(err)
	}
	canonical, canonicalErr := github.ParseOrigin("https://github.com/" + resolved.CanonicalName)
	if number, e := strconv.ParseInt(resolved.ID, 10, 64); e != nil || number <= 0 || strconv.FormatInt(number, 10) != resolved.ID || canonicalErr != nil || canonical != checkout.Locator || !strings.EqualFold(resolved.CanonicalName, checkout.Locator) {
		return zero, ErrProviderIdentity
	}
	if err := g.verifyAccount(ctx, lease.Token, evidence); err != nil {
		return zero, err
	}
	lease.Token = ""
	current, err := gitinspect.InspectGitHub(ctx, path)
	if err != nil || !checkout.SameCheckout(current) {
		if canceled := ctx.Err(); canceled != nil {
			return zero, canceled
		}
		return zero, ErrCheckoutChanged
	}
	if err := g.authority.Verify(ctx, instanceID, current.Locator, evidence); err != nil {
		if canceled := ctx.Err(); canceled != nil {
			return zero, canceled
		}
		return zero, ErrCredentialChanged
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	return VerifiedCheckoutResolution{
		Resolution: Resolution{ContractVersion: 1, Identity: Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: instanceID, RepositoryID: resolved.ID}, CanonicalLocator: resolved.CanonicalName},
		Checkout:   current, Credential: evidence,
	}, nil
}
