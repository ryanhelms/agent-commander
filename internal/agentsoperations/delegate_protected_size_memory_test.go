package agentsoperations

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestProtectedDelegateBodySizeMemory(t *testing.T) {
	for _, tc := range []struct{ name, parent, prefix string }{
		{"ascii", "parent", "plain"},
		{"escaping", "parent<&", "<>&\n"},
		{"multibyte", "親�", "é界"},
		{"long parent", strings.Repeat("p", 4096), "task"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := DelegateInput{Name: "name", Task: tc.prefix, Client: "codex", Host: "host", Kind: "review", Key: "a,b"}
			body, err := ProtectedDelegateBody(tc.parent, in)
			if err != nil {
				t.Fatal(err)
			}
			initial, err := body.MarshalJSON()
			if err != nil {
				t.Fatal(err)
			}
			in.Task += strings.Repeat("x", protectedDelegateBodyLimit-len(initial))
			body, err = ProtectedDelegateBody(tc.parent, in)
			if err != nil {
				t.Fatalf("exact boundary rejected: %v", err)
			}
			raw, err := body.MarshalJSON()
			if err != nil || len(raw) != protectedDelegateBodyLimit {
				t.Fatalf("exact body length=%d err=%v", len(raw), err)
			}
			var parsed map[string]string
			if err := json.Unmarshal(raw, &parsed); err != nil || parsed["parent_id"] != tc.parent || parsed["task"] != in.Task || parsed["idempotency_key"] != "a,b" {
				t.Fatal("encoded effective fields changed")
			}
			in.Task += "x"
			if _, err := ProtectedDelegateBody(tc.parent, in); err == nil || !strings.Contains(err.Error(), "no request sent") {
				t.Fatalf("over limit: %v", err)
			}
			// A nil client would panic if this path attempted transport.
			if _, err := DelegateProtected(context.Background(), nil, "/v1/runs/run", tc.parent, in); err == nil || !strings.Contains(err.Error(), "no request sent") {
				t.Fatalf("over limit dispatched: %v", err)
			}
		})
	}
	if _, err := ProtectedDelegateBody(strings.Repeat("p", protectedDelegateBodyLimit+1), DelegateInput{Name: "n", Task: "t"}); err == nil {
		t.Fatal("oversized raw input accepted")
	}
}
