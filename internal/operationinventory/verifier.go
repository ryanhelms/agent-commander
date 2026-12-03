package operationinventory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// Context is supplied by a trusted caller which independently verifies the Git
// objects, identities and evidence. Values in this structure are not proof.
type Context struct {
	Version                  int    `json:"version"`
	Base                     string `json:"base"`
	Head                     string `json:"head"`
	MergeTree                string `json:"merge_tree"`
	CollectorSHA256          string `json:"collector_sha256"`
	VerifierSHA256           string `json:"verifier_sha256"`
	BaseInventorySHA256      string `json:"base_inventory_sha256"`
	CandidateInventorySHA256 string `json:"candidate_inventory_sha256"`
}

type Coverage struct {
	Scope          string `json:"scope"`
	Complete       bool   `json:"complete"`
	EvidenceSHA256 string `json:"evidence_sha256"`
}
type Closure struct {
	Scope          string `json:"scope"`
	Reason         string `json:"reason"`
	EvidenceSHA256 string `json:"evidence_sha256"`
}

// Evidence must be authenticated and checked for substantive completeness by
// the caller independently of the candidate. This package cannot do that.
type Evidence struct {
	Version  int        `json:"version"`
	Context  Context    `json:"context"`
	Coverage []Coverage `json:"coverage"`
	Closures []Closure  `json:"closures"`
}
type Result struct {
	Version        int      `json:"version"`
	Context        Context  `json:"context"`
	ClosedScopes   []string `json:"closed_scopes"`
	EvidenceSHA256 string   `json:"evidence_sha256"`
}

var oid = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
var digest = regexp.MustCompile(`^[0-9a-f]{64}$`)
var contextFields = []string{"version", "base", "head", "merge_tree", "collector_sha256", "verifier_sha256", "base_inventory_sha256", "candidate_inventory_sha256"}
var coverageScopes = []string{"dynamic/frontend", "dynamic/network", "dynamic/plugin-generations"}

func strictDecode(raw []byte, dst any) error {
	if err := ValidateJSON(raw); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(dst)
}
func validateContext(c Context) error {
	if c.Version != 1 || !oid.MatchString(c.Base) || !oid.MatchString(c.Head) || !oid.MatchString(c.MergeTree) || len(c.Base) != len(c.Head) || len(c.Head) != len(c.MergeTree) {
		return errors.New("invalid version or Git object identities")
	}
	for _, v := range []string{c.CollectorSHA256, c.VerifierSHA256, c.BaseInventorySHA256, c.CandidateInventorySHA256} {
		if !digest.MatchString(v) {
			return errors.New("invalid SHA-256 identity")
		}
	}
	return nil
}

// DecodeContext and DecodeEvidence reject duplicates, unknown or missing fields
// and ambiguous JSON before interpreting any values.
func DecodeContext(raw []byte) (Context, error) {
	var c Context
	if err := ValidateJSON(raw); err != nil {
		return c, err
	}
	if err := requiredFields(raw, contextFields); err != nil {
		return c, err
	}
	if err := strictDecode(raw, &c); err != nil {
		return c, err
	}
	return c, validateContext(c)
}
func DecodeEvidence(raw []byte) (Evidence, error) {
	var e Evidence
	if err := ValidateJSON(raw); err != nil {
		return e, err
	}
	if err := requiredFields(raw, []string{"version", "context", "coverage", "closures"}); err != nil {
		return e, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return e, err
	}
	if _, err := DecodeContext(fields["context"]); err != nil {
		return e, err
	}
	for _, part := range []struct {
		key    string
		fields []string
	}{{"coverage", []string{"scope", "complete", "evidence_sha256"}}, {"closures", []string{"scope", "reason", "evidence_sha256"}}} {
		var rows []json.RawMessage
		if err := json.Unmarshal(fields[part.key], &rows); err != nil || rows == nil {
			return e, fmt.Errorf("invalid %s", part.key)
		}
		for _, row := range rows {
			if err := requiredFields(row, part.fields); err != nil {
				return e, err
			}
		}
	}
	if err := strictDecode(raw, &e); err != nil {
		return e, err
	}
	if e.Version != 1 {
		return e, errors.New("unsupported evidence version")
	}
	return e, nil
}
func hash(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }

// Verify compares snapshots under separately supplied assertions. A successful
// result is conditional, not authenticated evidence or an authorization.
func Verify(baseRaw, candidateRaw []byte, c Context, e Evidence) (Result, error) {
	var result Result
	if err := validateContext(c); err != nil {
		return result, err
	}
	if e.Version != 1 || e.Context != c || e.Coverage == nil || e.Closures == nil {
		return result, errors.New("evidence does not match trusted context")
	}
	if hash(baseRaw) != c.BaseInventorySHA256 || hash(candidateRaw) != c.CandidateInventorySHA256 {
		return result, errors.New("inventory digest mismatch")
	}
	base, err := parseComparableInventory(baseRaw)
	if err != nil {
		return result, fmt.Errorf("base inventory: %w", err)
	}
	candidate, err := parseComparableInventory(candidateRaw)
	if err != nil {
		return result, fmt.Errorf("candidate inventory: %w", err)
	}
	// Freeze registrations in both directions: additions also require future
	// verified adapter and coverage support before this prototype can pass them.
	for _, pair := range []struct {
		label string
		a, b  map[string]string
	}{{"command", base.commands, candidate.commands}, {"option", base.options, candidate.options}, {"route", base.routes, candidate.routes}, {"MCP tool", base.tools, candidate.tools}, {"binding", base.bindings, candidate.bindings}} {
		keys := make([]string, 0, len(pair.a)+len(pair.b))
		for k := range pair.a {
			keys = append(keys, k)
		}
		for k := range pair.b {
			if _, ok := pair.a[k]; !ok {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			a, aok := pair.a[k]
			b, bok := pair.b[k]
			if !aok || !bok || a != b {
				return result, fmt.Errorf("%s %q added, removed or changed", pair.label, k)
			}
		}
	}
	coverage := map[string]bool{}
	for _, v := range e.Coverage {
		if !slices.Contains(coverageScopes, v.Scope) || coverage[v.Scope] || !v.Complete || !digest.MatchString(v.EvidenceSHA256) {
			return result, errors.New("invalid or unknown dynamic coverage")
		}
		coverage[v.Scope] = true
	}
	for _, scope := range coverageScopes {
		if !coverage[scope] {
			return result, fmt.Errorf("missing dynamic coverage %q", scope)
		}
	}
	closures := map[string]Closure{}
	for _, v := range e.Closures {
		if !nonempty(v.Scope) || !nonempty(v.Reason) || !digest.MatchString(v.EvidenceSHA256) {
			return result, errors.New("invalid closure evidence")
		}
		if _, ok := closures[v.Scope]; ok {
			return result, errors.New("duplicate closure evidence")
		}
		closures[v.Scope] = v
	}
	keys := make([]string, 0, len(candidate.gaps))
	for k := range candidate.gaps {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, scope := range keys {
		if reason, ok := base.gaps[scope]; !ok || reason != candidate.gaps[scope] {
			return result, fmt.Errorf("new or changed gap %q", scope)
		}
	}
	closed := make([]string, 0)
	keys = keys[:0]
	for k := range base.gaps {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, scope := range keys {
		if _, ok := candidate.gaps[scope]; ok {
			continue
		}
		v, ok := closures[scope]
		if !ok || v.Reason != base.gaps[scope] {
			return result, fmt.Errorf("missing closure evidence for %q", scope)
		}
		closed = append(closed, scope)
		delete(closures, scope)
	}
	if len(closures) != 0 {
		return result, errors.New("unused closure evidence")
	}
	encoded, err := json.Marshal(e)
	if err != nil {
		return result, err
	}
	return Result{Version: 1, Context: c, ClosedScopes: closed, EvidenceSHA256: hash(encoded)}, nil
}
