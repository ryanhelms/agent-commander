package agentsoperations

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestProtectedDelegateResponseMemory(t *testing.T) {
	for _, raw := range []string{
		`{}`, `{"id":"sensitive-worker"}`, `{"receipt":"sensitive-receipt"}`,
		`{"nested":[null,{"ok":true}],"extra":"allowed"}`, `{"A":1,"a":1e10000,"value":"\ufffd"}`,
		"", " \n ", "null", "[]", `"worker"`, "1", "true", "{", "{} {}", `{"id":}`,
		`{"id":1,"id":2}`, `{"nested":{"x":1,"\u0078":2}}`, `{"v":"\ud800"}`,
		"{\"v\":\"" + string([]byte{0xff}) + "\"}", "{}" + strings.Repeat(" ", 4<<20),
	} {
		data := json.RawMessage(raw)
		before := bytes.Clone(data)
		err := ValidateProtectedDelegateResponse(data)
		if err == nil || err.Error() != "unexpected protected delegation response; outcome is unknown, reconcile before retrying" ||
			strings.Contains(err.Error(), "sensitive") || !bytes.Equal(data, before) {
			t.Errorf("unexpected response was accepted, changed or exposed: %v", err)
		}
	}
}
