// Package repocredentials defines the shared source-control credential
// authority contract and preserves the existing resource-token lookup format.
// A token lookup alone never authenticates a caller or grants repository access.
package repocredentials

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
)

// Evidence names a trusted credential selection and current revision. A
// service constructs this from its authenticated principal and credential
// authority, not from client-supplied display names, paths or context values.
type Evidence struct {
	AccountID    string `json:"-"`
	CredentialID string `json:"-"`
	Revision     string `json:"-"`
}

func (Evidence) String() string   { return "[redacted credential evidence]" }
func (Evidence) GoString() string { return "[redacted credential evidence]" }

// Lease is a short-lived credential and its authority evidence. Neither field
// is serialized implicitly; callers must never log a lease or expose it to a
// worker as a source-controlled setting.
type Lease struct {
	Token    string   `json:"-"`
	Evidence Evidence `json:"-"`
}

func (Lease) String() string   { return "[redacted repository credential]" }
func (Lease) GoString() string { return "[redacted repository credential]" }

// Authority is bound by the host to its verified principal, actor, operation,
// provider instance and scope. Acquire supplies a fresh token; Verify must
// confirm the same account, credential and capability revision remain current.
// A lookup or provider response alone never authorizes a later action.
type Authority interface {
	Acquire(context.Context, string, string) (Lease, error)
	Verify(context.Context, string, string, Evidence) error
}

// LegacyKey preserves the multiplayer device's existing persisted token key.
// The owner and resource values must come from an already authenticated
// session and owner-managed resource. This historical encoding is not a new
// identity or authorization mechanism.
func LegacyKey(owner, resource string) string {
	sum := sha256.Sum256([]byte(owner + "|" + resource))
	return hex.EncodeToString(sum[:])
}

// LookupLegacyResourceToken preserves the existing device selection semantics.
// The caller must separately verify current resource and capability grants.
// An unsuccessful lookup never returns a credential.
func LookupLegacyResourceToken(tokens map[string]string, currentUser, expectedUser, resource string) (string, bool) {
	token := tokens[LegacyKey(expectedUser, resource)]
	if token == "" || currentUser != expectedUser {
		return "", false
	}
	return token, true
}
