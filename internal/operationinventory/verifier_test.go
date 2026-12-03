package operationinventory

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func fixture(t *testing.T) ([]byte, Context, Evidence) {
	t.Helper()
	raw, err := os.ReadFile("../../cmd/agentctl/testdata/operation-inventory.json")
	if err != nil {
		t.Fatal(err)
	}
	c := Context{Version: 1, Base: strings.Repeat("1", 40), Head: strings.Repeat("2", 40), MergeTree: strings.Repeat("3", 40), CollectorSHA256: strings.Repeat("4", 64), VerifierSHA256: strings.Repeat("5", 64), BaseInventorySHA256: hash(raw), CandidateInventorySHA256: hash(raw)}
	e := Evidence{Version: 1, Context: c, Closures: []Closure{}}
	for _, scope := range coverageScopes {
		e.Coverage = append(e.Coverage, Coverage{Scope: scope, Complete: true, EvidenceSHA256: strings.Repeat("6", 64)})
	}
	return raw, c, e
}
func mutate(t *testing.T, raw []byte, f func(map[string]any)) []byte {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	f(v)
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func TestVerifyRejectsUnauthenticatedChangesAndMissingCoverage(t *testing.T) {
	raw, c, e := fixture(t)
	result, err := Verify(raw, raw, c, e)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Verify(raw, raw, c, e)
	if err != nil || result.EvidenceSHA256 != again.EvidenceSHA256 || len(result.ClosedScopes) != 0 {
		t.Fatal("nondeterministic result")
	}
	for _, tc := range []struct {
		name string
		edit func(*Context, *Evidence)
	}{
		{"missing coverage", func(_ *Context, e *Evidence) { e.Coverage = e.Coverage[1:] }},
		{"incomplete coverage", func(_ *Context, e *Evidence) { e.Coverage[0].Complete = false }},
		{"unknown coverage", func(_ *Context, e *Evidence) { e.Coverage[0].Scope = "dynamic/new" }},
		{"duplicate coverage", func(_ *Context, e *Evidence) { e.Coverage = append(e.Coverage, e.Coverage[0]) }},
		{"missing evidence digest", func(_ *Context, e *Evidence) { e.Coverage[0].EvidenceSHA256 = "" }},
		{"base moved", func(_ *Context, e *Evidence) { e.Context.Base = strings.Repeat("a", 40) }},
		{"head changed", func(_ *Context, e *Evidence) { e.Context.Head = strings.Repeat("a", 40) }},
		{"tree changed", func(_ *Context, e *Evidence) { e.Context.MergeTree = strings.Repeat("a", 40) }},
		{"collector changed", func(_ *Context, e *Evidence) { e.Context.CollectorSHA256 = strings.Repeat("a", 64) }},
		{"verifier changed", func(_ *Context, e *Evidence) { e.Context.VerifierSHA256 = strings.Repeat("a", 64) }},
		{"empty context", func(c *Context, _ *Evidence) { c.Base = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, c, e := fixture(t)
			tc.edit(&c, &e)
			if _, err := Verify(raw, raw, c, e); err == nil {
				t.Fatal("accepted incomplete or mismatched evidence")
			}
		})
	}
}
func TestVerifyGapClosuresRequireMatchingEvidence(t *testing.T) {
	raw, c, e := fixture(t)
	var removed map[string]any
	candidate := mutate(t, raw, func(v map[string]any) {
		g := v["unresolved"].([]any)
		removed = g[0].(map[string]any)
		v["unresolved"] = g[1:]
	})
	c.CandidateInventorySHA256 = hash(candidate)
	e.Context = c
	if _, err := Verify(raw, candidate, c, e); err == nil {
		t.Fatal("accepted dropped gap without evidence")
	}
	e.Closures = []Closure{{Scope: removed["scope"].(string), Reason: removed["reason"].(string), EvidenceSHA256: strings.Repeat("a", 64)}}
	result, err := Verify(raw, candidate, c, e)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ClosedScopes) != 1 || result.ClosedScopes[0] != e.Closures[0].Scope {
		t.Fatal("missing closure")
	}
	e.Closures[0].Reason = "wrong"
	if _, err := Verify(raw, candidate, c, e); err == nil {
		t.Fatal("accepted mismatched reason")
	}
	e.Closures[0].Reason = removed["reason"].(string)
	e.Closures = append(e.Closures, e.Closures[0])
	if _, err := Verify(raw, candidate, c, e); err == nil {
		t.Fatal("accepted duplicate evidence")
	}
}
func TestVerifyRejectsInventoryRegression(t *testing.T) {
	raw, _, _ := fixture(t)
	for _, tc := range []struct {
		name string
		f    func(map[string]any)
	}{
		{"removed command", func(v map[string]any) { v["commands"] = v["commands"].([]any)[1:] }},
		{"added command", func(v map[string]any) {
			a := v["commands"].([]any)
			v["commands"] = append(a, map[string]any{"name": "extra", "dispatcher": "call", "in_usage": false})
		}},
		{"removed route", func(v map[string]any) { v["routes"] = v["routes"].([]any)[1:] }},
		{"removed MCP", func(v map[string]any) { v["mcp"] = v["mcp"].([]any)[1:] }},
		{"removed binding", func(v map[string]any) { v["bindings"] = []any{} }},
		{"new gap", func(v map[string]any) {
			v["unresolved"] = append(v["unresolved"].([]any), map[string]any{"scope": "new", "reason": "missing"})
		}},
		{"duplicate gap", func(v map[string]any) { a := v["unresolved"].([]any); v["unresolved"] = append(a, a[0]) }},
		{"changed option", func(v map[string]any) {
			for _, x := range v["commands"].([]any) {
				m := x.(map[string]any)
				if a, ok := m["options"].([]any); ok && len(a) > 0 {
					a[0].(map[string]any)["default"] = "tampered"
					return
				}
			}
			t.Fatal("fixture has no options")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := mutate(t, raw, tc.f)
			_, c, e := fixture(t)
			c.CandidateInventorySHA256 = hash(candidate)
			e.Context = c
			if _, err := Verify(raw, candidate, c, e); err == nil {
				t.Fatal("accepted regression")
			}
		})
	}
	_, c, e := fixture(t)
	if _, err := Verify(raw, append(raw, ' '), c, e); err == nil {
		t.Fatal("accepted changed inventory bytes")
	}
}
func TestStrictContextAndEvidence(t *testing.T) {
	_, c, e := fixture(t)
	ctx, _ := json.Marshal(c)
	ev, _ := json.Marshal(e)
	if _, err := DecodeContext(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeEvidence(ev); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{[]byte(`{}`), bytes.Replace(ctx, []byte(`"version":1`), []byte(`"version":1,"version":1`), 1), bytes.Replace(ctx, []byte(`"base":`), []byte(`"Base":`), 1), append(append([]byte(nil), ctx...), []byte(` {}`)...)} {
		if _, err := DecodeContext(bad); err == nil {
			t.Fatal("accepted bad context")
		}
	}
	for _, bad := range [][]byte{[]byte(`{}`), bytes.Replace(ev, []byte(`"complete":true`), []byte(`"complete":null`), 1), bytes.Replace(ev, []byte(`"coverage":`), []byte(`"Coverage":`), 1), bytes.Replace(ev, []byte(`"closures":[]`), []byte(`"closures":null`), 1)} {
		if _, err := DecodeEvidence(bad); err == nil {
			t.Fatal("accepted bad evidence")
		}
	}
}
