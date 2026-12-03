package repocredentials

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func freshTestToken(t *testing.T) string {
	t.Helper()
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		t.Fatal("could not generate test credential")
	}
	return hex.EncodeToString(token[:])
}

func TestLegacyLookupPreservesPersistedKeyAndSessionScope(t *testing.T) {
	digest := sha256.Sum256([]byte("owner-id|resource-id"))
	key := LegacyKey("owner-id", "resource-id")
	if key != hex.EncodeToString(digest[:]) {
		t.Fatal("legacy key format changed")
	}
	token := freshTestToken(t)
	tokens := map[string]string{key: token}
	if got, ok := LookupLegacyResourceToken(tokens, "owner-id", "owner-id", "resource-id"); !ok || got != token {
		t.Fatal("authorized legacy lookup failed")
	}
	for _, tc := range []struct{ current, expected, resource string }{
		{"other", "owner-id", "resource-id"},
		{"owner-id", "owner-id", "other"},
	} {
		if got, ok := LookupLegacyResourceToken(tokens, tc.current, tc.expected, tc.resource); ok || got != "" {
			t.Fatal("mismatched session or resource returned a token")
		}
	}
}

func TestLeaseDoesNotImplicitlySerializeOrFormatSecrets(t *testing.T) {
	token := freshTestToken(t)
	lease := Lease{Token: token, Evidence: Evidence{AccountID: "private-account", CredentialID: "private-credential", Revision: "r1"}}
	raw, err := json.Marshal(lease)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{string(raw), fmt.Sprintf("%v", lease), fmt.Sprintf("%+v", lease), fmt.Sprintf("%#v", lease), fmt.Sprintf("%q", lease), fmt.Sprintf("%x", lease)} {
		if strings.Contains(value, token) || strings.Contains(value, hex.EncodeToString([]byte(token))) || strings.Contains(value, "private-account") || strings.Contains(value, "private-credential") {
			t.Fatal("lease disclosed sensitive data")
		}
	}
	evidence, err := json.Marshal(lease.Evidence)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{string(evidence), fmt.Sprintf("%+v", lease.Evidence), fmt.Sprintf("%#v", lease.Evidence)} {
		if strings.Contains(value, "private-account") || strings.Contains(value, "private-credential") {
			t.Fatalf("evidence disclosed private data: %s", value)
		}
	}
}
