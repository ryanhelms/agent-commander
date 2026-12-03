package repositories

import (
	"context"
	"errors"
	"regexp"

	"agentcommander.network/hostkit/github"
)

const GitHubProviderID = "commander.github"

var (
	ErrInvalidInstance        = errors.New("invalid repository provider instance")
	ErrCredentialsUnavailable = errors.New("repository provider credentials unavailable")
	instanceIDPattern         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
)

// CredentialSource obtains a fresh credential for the selected instance and
// repository. Implementations must derive the caller and its authority from
// trusted service state, rather than request-provided identity claims.
type CredentialSource func(ctx context.Context, instanceID, locator string) (string, error)

type githubClient interface {
	ResolveRepository(context.Context, string, string) (github.RepositoryIdentity, error)
}

// GitHub resolves only github.com repositories. A separate configured adapter
// is needed for a GitHub Enterprise instance.
type GitHub struct {
	instanceID string
	credential CredentialSource
	client     githubClient
}

func NewGitHub(instanceID string, credential CredentialSource) (*GitHub, error) {
	return newGitHub(instanceID, credential, github.New())
}

func newGitHub(instanceID string, credential CredentialSource, client githubClient) (*GitHub, error) {
	if !instanceIDPattern.MatchString(instanceID) || credential == nil || client == nil {
		return nil, ErrInvalidInstance
	}
	return &GitHub{instanceID: instanceID, credential: credential, client: client}, nil
}

func (g *GitHub) Resolve(ctx context.Context, instanceID, origin string) (Resolution, error) {
	if g == nil || instanceID != g.instanceID {
		return Resolution{}, ErrInvalidInstance
	}
	if err := ctx.Err(); err != nil {
		return Resolution{}, err
	}
	locator, err := github.ParseOrigin(origin)
	if err != nil {
		return Resolution{}, err
	}
	token, err := g.credential(ctx, g.instanceID, locator)
	if canceled := ctx.Err(); canceled != nil {
		return Resolution{}, canceled
	}
	if err != nil || token == "" {
		return Resolution{}, ErrCredentialsUnavailable
	}
	identity, err := g.client.ResolveRepository(ctx, token, locator)
	if err != nil {
		return Resolution{}, err
	}
	if err := ctx.Err(); err != nil {
		return Resolution{}, err
	}
	return Resolution{ContractVersion: 1, Identity: Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: g.instanceID, RepositoryID: identity.ID}, CanonicalLocator: identity.CanonicalName}, nil
}

var _ Resolver = (*GitHub)(nil)
