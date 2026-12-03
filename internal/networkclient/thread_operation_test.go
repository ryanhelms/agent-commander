package networkclient

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

type threadCapture struct {
	verb  string
	raw   json.RawMessage
	calls int
}

func (c *threadCapture) PostDevice(_ context.Context, verb string, raw json.RawMessage) (json.RawMessage, error) {
	c.verb = verb
	c.raw = append([]byte(nil), raw...)
	c.calls++
	return json.RawMessage(`{"ok":true}`), nil
}
func TestThreadBindingInvokesItsFixedDeviceTarget(t *testing.T) {
	binding := ThreadBinding()
	if !binding.Valid() || binding.ID() != ThreadOperationID || binding.Version() != ThreadOperationVersion || binding.Target() != "POST /coordinator/thread" {
		t.Fatalf("binding: %+v", binding)
	}
	c := new(threadCapture)
	in := json.RawMessage(`{"request":"req","text":""}`)
	out, err := binding.Invoke(context.Background(), c, in)
	if err != nil || c.calls != 1 || c.verb != "thread" || string(c.raw) != string(in) || string(out) != `{"ok":true}` {
		t.Fatalf("invoke: %+v %s %v", c, out, err)
	}
	if _, err := binding.Invoke(context.Background(), nil, in); err == nil {
		t.Fatal("nil transport accepted")
	}
}
func TestThreadCLIGrammarPreservesPresenceAndFlags(t *testing.T) {
	str := func(s string) *string { return &s }
	tests := []struct {
		name string
		args []string
		want ThreadInput
		bad  bool
	}{
		{"omitted", []string{"req"}, ThreadInput{Request: "req"}, false},
		{"explicit empty", []string{"--text=", "req"}, ThreadInput{Request: "req", Text: str("")}, false},
		{"single dash", []string{"-text", " literal $HOME `x`\n", "req"}, ThreadInput{Request: "req", Text: str(" literal $HOME `x`\n")}, false},
		{"last repeated", []string{"--text=first", "--text=last", "req"}, ThreadInput{Request: "req", Text: str("last")}, false},
		{"end options", []string{"--", "-request"}, ThreadInput{Request: "-request"}, false},
		{"positional stops flags", []string{"req", "--text=x"}, ThreadInput{}, true},
		{"missing value", []string{"--text"}, ThreadInput{}, true},
		{"extra positional", []string{"a", "b"}, ThreadInput{}, true},
		{"unknown flag", []string{"--other", "req"}, ThreadInput{}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseThreadCLI(tc.args)
			if (err != nil) != tc.bad || (!tc.bad && !reflect.DeepEqual(got, tc.want)) {
				t.Fatalf("got %+v %v want %+v bad=%v", got, err, tc.want, tc.bad)
			}
			if !tc.bad {
				raw, e := got.JSON()
				if e != nil || !json.Valid(raw) {
					t.Fatalf("JSON %s %v", raw, e)
				}
				var fields map[string]json.RawMessage
				_ = json.Unmarshal(raw, &fields)
				_, present := fields["text"]
				if present != (tc.want.Text != nil) {
					t.Fatalf("text presence changed: %s", raw)
				}
			}
		})
	}
	if _, err := ParseThreadCLI(nil); err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("missing request: %v", err)
	}
}
