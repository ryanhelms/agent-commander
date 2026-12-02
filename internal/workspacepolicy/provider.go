package workspacepolicy

import (
	"regexp"
	"strings"
	"time"
	"unicode"

	"agentcommander/internal/authorization"
)

// RepositoryIdentity identifies a repository in a configured provider
// instance. The service verifies it before publishing an attachment.
type RepositoryIdentity struct {
	ContractVersion int
	ProviderID      string
	InstanceID      string
	RepositoryID    string
}

// ProviderCapability is current authority evidence, supplied by a trusted
// publisher. It contains no credential or credential identifier. A zero
// ExpiresAt means the evidence has no time-based expiration.
type ProviderCapability struct {
	Principal authorization.Principal
	Identity  RepositoryIdentity
	Action    string
	Verified  bool
	Active    bool
	ExpiresAt time.Time
}

type providerCapabilityKey struct {
	principal authorization.Principal
	identity  RepositoryIdentity
	action    string
}

var providerIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
var providerInstancePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

func validProviderValue(value string) bool {
	return value != "" && strings.TrimSpace(value) == value && !strings.ContainsFunc(value, unicode.IsControl)
}

func validRepositoryIdentity(identity RepositoryIdentity) bool {
	return identity.ContractVersion == 1 && len(identity.ProviderID) <= 64 && providerIDPattern.MatchString(identity.ProviderID) &&
		len(identity.InstanceID) <= 128 && providerInstancePattern.MatchString(identity.InstanceID) &&
		identity.RepositoryID != "" && len(identity.RepositoryID) <= 512 && !strings.ContainsFunc(identity.RepositoryID, unicode.IsSpace) &&
		!strings.ContainsFunc(identity.RepositoryID, unicode.IsControl)
}

// permitsProvider intersects current provider evidence with every attachment
// affected by this operation. The service must recheck its authoritative
// evidence source before execution and before delivering any result.
func (s *policySnapshot) permitsProvider(request authorization.Request, op Operation) bool {
	attachments := s.selectedAttachments(request, op)
	if len(attachments) == 0 {
		return false
	}
	now := time.Now()
	for _, attachment := range attachments {
		identity, found := s.attachmentIdentities[attachment]
		if !found {
			return false
		}
		key := providerCapabilityKey{principal: request.Principal, identity: identity, action: op.ProviderAction}
		capability, found := s.providerCapabilities[key]
		if !found || !capability.Verified || !capability.Active || (!capability.ExpiresAt.IsZero() && !now.Before(capability.ExpiresAt)) {
			return false
		}
	}
	return true
}
