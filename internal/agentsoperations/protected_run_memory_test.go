package agentsoperations

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProtectedRunBodyMemory(t *testing.T) {
	in := ProtectedRunInput{ProjectID: "../opaque%é<&", Task: "do <& é", Client: "client", Key: "a,b"}
	body, err := ProtectedRunBody(in)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := body.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if json.Unmarshal(raw, &got) != nil || got["project_id"] != in.ProjectID || got["task"] != in.Task || got["client"] != in.Client || got["idempotency_key"] != in.Key {
		t.Fatalf("fields changed: %q", raw)
	}
	if !strings.Contains(string(raw), `\u003c`) || !strings.Contains(string(raw), `\u0026`) {
		t.Fatalf("expected JSON escaping: %q", raw)
	}
	in.Task += strings.Repeat("x", protectedRunBodyLimit-len(raw))
	body, err = ProtectedRunBody(in)
	if err != nil {
		t.Fatalf("exact limit: %v", err)
	}
	raw, err = body.MarshalJSON()
	if err != nil || len(raw) != protectedRunBodyLimit {
		t.Fatalf("boundary length=%d err=%v", len(raw), err)
	}
	in.Task += "x"
	if _, err = ProtectedRunBody(in); err == nil || !strings.Contains(err.Error(), "no request sent") {
		t.Fatalf("over limit: %v", err)
	}
	in = ProtectedRunInput{ProjectID: "id", Task: "task"}
	body, err = ProtectedRunBody(in)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = body.MarshalJSON()
	if json.Unmarshal(raw, &got) != nil {
		t.Fatal("invalid body")
	}
	// Decode into a fresh map to distinguish omission from an empty value.
	var omitted map[string]string
	if json.Unmarshal(raw, &omitted) != nil || len(omitted) != 2 {
		t.Fatalf("empty optional fields not omitted: %q", raw)
	}
	for _, bad := range []ProtectedRunInput{
		{ProjectID: " ", Task: "task"}, {ProjectID: "id", Task: "\u00a0"},
		{ProjectID: string([]byte{0xff}), Task: "task"}, {ProjectID: "id", Task: string([]byte{0xff})},
		{ProjectID: "id", Task: "task", Client: string([]byte{0xff})}, {ProjectID: "id", Task: "task", Key: string([]byte{0xff})},
		{ProjectID: "id", Task: "task", Key: strings.Repeat("é", 129)},
	} {
		if _, err := ProtectedRunBody(bad); err == nil {
			t.Fatalf("invalid input accepted: %+v", bad)
		}
	}
	if _, err := ProtectedRunBody(ProtectedRunInput{ProjectID: "�", Task: "�", Key: strings.Repeat("é", 128)}); err != nil {
		t.Fatalf("valid replacement or key rejected: %v", err)
	}
}
