package agentsoperations

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestProtectedDelegateValidation(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		valid bool
	}{
		{`{"name":"n","task":"t"}`, true},
		{`{"name":"n","task":"t","client":"","idempotency_key":""}`, true},
		{`{"name":"n","task":"t","client":null}`, false},
		{`{"name":"n","task":"t","client":1}`, false},
		{`{"name":"n","task":"t","Name":"x"}`, false},
		{`{"name":"n","task":"t","name":"x"}`, false},
		{`{"name":"n","task":"t","na\u006de":"x"}`, false},
		{`{"name":"\ud800","task":"t"}`, false},
		{"{\"name\":\"" + string([]byte{0xff}) + "\",\"task\":\"t\"}", false},
		{`{"name":"\ufffd","task":"t"}`, true},
		{`{"name":"�","task":"t"}`, true},
		{`{"name":"n","task":"t","parent_id":"override"}`, false},
		{`{"name":"n"}`, false},
		{`{"name":"n","task":"t"} {}`, false},
	} {
		if err := ValidateProtectedArguments(json.RawMessage(tc.raw)); (err == nil) != tc.valid {
			t.Errorf("%s: valid=%v err=%v", tc.raw, tc.valid, err)
		}
	}
	for _, in := range []DelegateInput{{Name: " ", Task: "t"}, {Name: "n", Task: "\n"}, {Name: "n", Task: "t", Kind: "other"}, {Name: "n", Task: "t", Key: strings.Repeat("x", 257)}} {
		if _, err := ProtectedDelegateRequest("p", in); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}
	want := map[string]string{"parent_id": "p", "name": "n", "task": "t", "kind": "review", "idempotency_key": strings.Repeat("x", 256)}
	got, err := ProtectedDelegateRequest("p", DelegateInput{Name: "n", Task: "t", Kind: "review", Key: strings.Repeat("x", 256)})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v: %v", got, err)
	}
}
