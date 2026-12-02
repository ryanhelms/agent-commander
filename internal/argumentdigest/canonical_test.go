package argumentdigest

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestCanonicalV1Golden(t *testing.T) {
	cases := []struct{ in, want string }{
		{` { "z":[1.0,-0,true,null],"a":"\ud83d\ude80\n" } `, "{\"a\":\"🚀\\u000a\",\"z\":[1.0,-0,true,null]}"},
		{`{"b":"\\\/\"\b\f\r\t","a":{}}`, `{"a":{},"b":"\\/\"\u0008\u000c\u000d\u0009"}`},
		{`{"é":1,"e\u0301":2,"a":1e+0}`, "{\"a\":1e+0,\"é\":2,\"é\":1}"},
		{`{"\u0061":1}`, `{"a":1}`},
	}
	for _, tc := range cases {
		got, err := CanonicalV1([]byte(tc.in))
		if err != nil || string(got) != tc.want {
			t.Errorf("canonical %q = %q, want %q (%v)", tc.in, got, tc.want, err)
		}
		if !json.Valid(got) {
			t.Errorf("output is invalid JSON: %q", got)
		}
	}
	for _, variant := range []string{`{"x":1}`, `{"x":1.0}`, `{"x":1e0}`, `{"x":-0}`, `{"x":0}`} {
		got, err := CanonicalV1([]byte(variant))
		if err != nil || string(got) != variant {
			t.Errorf("number changed: %q %v", got, err)
		}
	}
}

func TestCanonicalV1RejectsMalformed(t *testing.T) {
	cases := [][]byte{
		[]byte(`null`), []byte(`[]`), []byte(`{"a":1,"a":2}`), []byte(`{"a":1,"\u0061":2}`),
		[]byte(`{"a":[{"x":1,"x":2}]}`), []byte(`{"a":"\ud800"}`), []byte(`{"a":"\udc00"}`),
		[]byte(`{"a":"\ud800\u0041"}`), []byte(`{"a":"\ud800\ud800"}`), []byte(`{"a":"\u000g"}`),
		[]byte(`{"a":01}`), []byte(`{"a":-}`), []byte(`{"a":1.}`), []byte(`{"a":1e+}`), []byte(`{"a":+1}`),
		[]byte(`{"a":true} {}`), []byte(`{"a":true,}`), []byte(`{"a":[1,]}`), []byte(`{"a":"\x"}`),
		[]byte("{\"a\":\"\x01\"}"), append([]byte(`{"a":"`), 0xff, '"', '}'), []byte(`{"a":`), nil,
	}
	for _, raw := range cases {
		got, err := CanonicalV1(raw)
		if !errors.Is(err, ErrInvalid) || got != nil {
			t.Errorf("accepted %q => %q %v", raw, got, err)
		}
	}
}

func TestCanonicalV1RejectsCaseFoldAmbiguity(t *testing.T) {
	type request struct {
		Role string `json:"role"`
	}
	first := []byte(`{"Role":"admin","role":"reader"}`)
	second := []byte(`{"role":"reader","Role":"admin"}`)
	var a, b request
	if err := json.Unmarshal(first, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(second, &b); err != nil {
		t.Fatal(err)
	}
	if a.Role != "reader" || b.Role != "admin" {
		t.Fatalf("test did not reproduce order-dependent decoding: %q %q", a.Role, b.Role)
	}
	key := make([]byte, MinKeySize)
	for _, raw := range [][]byte{first, second} {
		if _, err := MACV1("v1:test", key, [][]byte{[]byte("scope")}, raw); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted ambiguous input %s: %v", raw, err)
		}
	}
	for _, input := range []string{
		`{"K":1,"K":2}`, `{"S":1,"ſ":2}`, `{"Σ":1,"ς":2}`,
		`{"outer":[{"Role":1,"role":2}]}`, `{"a":1,"\u0041":2}`,
	} {
		if _, err := CanonicalV1([]byte(input)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted case-fold alias %q: %v", input, err)
		}
	}
	for _, input := range []string{`{"left":{"Role":1},"right":{"role":2}}`, `{"Straße":1,"STRASSE":2}`} {
		if _, err := CanonicalV1([]byte(input)); err != nil {
			t.Fatalf("rejected non-conflicting names %q: %v", input, err)
		}
	}
}

func TestCanonicalV1BoundsExpandedOutput(t *testing.T) {
	// Each two-byte input escape becomes a six-byte canonical control escape.
	makeInput := func(count int) []byte { return []byte(`{"s":"` + strings.Repeat(`\n`, count) + `"}`) }
	within := (MaxInput - len(`{"s":""}`)) / 6
	out, err := CanonicalV1(makeInput(within))
	if err != nil || len(out) > MaxInput {
		t.Fatalf("within bound: size %d, %v", len(out), err)
	}
	again, err := CanonicalV1(out)
	if err != nil || !bytes.Equal(out, again) {
		t.Fatalf("bounded output failed to round trip: %v", err)
	}
	for _, count := range []int{within + 1, 12000} {
		if _, err := CanonicalV1(makeInput(count)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted output expansion of %d controls: %v", count, err)
		}
	}
}

func TestCanonicalV1Limits(t *testing.T) {
	validDepth := `{"x":` + strings.Repeat("[", MaxDepth-2) + `0` + strings.Repeat("]", MaxDepth-2) + `}`
	badDepth := `{"x":` + strings.Repeat("[", MaxDepth-1) + `0` + strings.Repeat("]", MaxDepth-1) + `}`
	validValues := `{"x":[` + strings.Repeat("0,", MaxValues-3) + `0]}`
	badValues := `{"x":[` + strings.Repeat("0,", MaxValues-2) + `0]}`
	validNumber := `{"x":` + strings.Repeat("1", MaxNumber) + `}`
	badNumber := `{"x":` + strings.Repeat("1", MaxNumber+1) + `}`
	for _, raw := range []string{validDepth, validValues, validNumber} {
		if _, err := CanonicalV1([]byte(raw)); err != nil {
			t.Fatalf("valid limit rejected: %v", err)
		}
	}
	for _, raw := range []string{badDepth, badValues, badNumber, `{"x":"` + strings.Repeat("a", MaxInput) + `"}`} {
		if _, err := CanonicalV1([]byte(raw)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid limit accepted: %v", err)
		}
	}
}

func TestMACV1GoldenAndSeparation(t *testing.T) {
	key := make([]byte, MinKeySize)
	for i := range key {
		key[i] = byte(i)
	}
	args := []byte(` {"z":[1.0,-0,true,null],"a":"rocket"}`)
	ctx := [][]byte{[]byte("agent-1"), []byte("project-7")}
	tag, err := MACV1("v1:sample", key, ctx, args)
	if err != nil || hex.EncodeToString(tag[:]) != "98ce1c9c8e63fc4990e95a34748829cf7c2eef2570f6d5e11f6b763425984fad" {
		t.Fatalf("golden tag: %x %v", tag, err)
	}
	ok, err := VerifyV1("v1:sample", key, ctx, []byte(`{"a":"rocket","z":[1.0,-0,true,null]}`), tag[:])
	if err != nil || !ok {
		t.Fatalf("equivalent input did not verify: %v", err)
	}
	for _, changed := range []struct {
		key  []byte
		ctx  [][]byte
		args []byte
	}{
		{append([]byte{99}, key[1:]...), ctx, args},
		{key, [][]byte{[]byte("agent-2"), []byte("project-7")}, args},
		{key, [][]byte{[]byte("project-7"), []byte("agent-1")}, args},
		{key, ctx, []byte(`{"a":"rocket","z":[1,-0,true,null]}`)},
	} {
		ok, err := VerifyV1("v1:sample", changed.key, changed.ctx, changed.args, tag[:])
		if err != nil || ok {
			t.Fatalf("changed binding verified: %v", err)
		}
	}
	a, _ := MACV1("v1:sample", key, [][]byte{[]byte("ab"), []byte("c")}, []byte(`{}`))
	b, _ := MACV1("v1:sample", key, [][]byte{[]byte("a"), []byte("bc")}, []byte(`{}`))
	if bytes.Equal(a[:], b[:]) {
		t.Fatal("ambiguous context framing")
	}
	otherID, err := MACV1("v1:rotated", key, ctx, args)
	if err != nil || bytes.Equal(tag[:], otherID[:]) {
		t.Fatal("key ID was not authenticated")
	}
	if ok, err := VerifyV1("v1:rotated", key, ctx, args, tag[:]); err != nil || ok {
		t.Fatal("accepted a tag for a different key ID")
	}
	if _, err := MACV1("v1:sample", append(key, 1), ctx, args); err != nil {
		t.Fatalf("rejected a longer key: %v", err)
	}
}

func TestMACV1RejectsBadInputs(t *testing.T) {
	key := make([]byte, MinKeySize)
	for _, tc := range []struct {
		key     []byte
		context [][]byte
		raw     []byte
	}{
		{key[:MinKeySize-1], [][]byte{[]byte("x")}, []byte(`{}`)},
		{key, nil, []byte(`{}`)}, {key, [][]byte{nil}, []byte(`{}`)},
		{key, make([][]byte, MaxContextFields+1), []byte(`{}`)},
		{key, [][]byte{make([]byte, MaxContextBytes+1)}, []byte(`{}`)},
		{key, [][]byte{[]byte("x")}, []byte(`{"x":1,"x":2}`)},
	} {
		if _, err := MACV1("v1:sample", tc.key, tc.context, tc.raw); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid input: %v", err)
		}
	}
	if _, err := VerifyV1("v1:sample", key, [][]byte{[]byte("x")}, []byte(`{}`), make([]byte, 31)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted bad tag: %v", err)
	}
	for _, id := range []string{"", "sample", "v1:", "v2:sample", "v1:secret\n", "v1:" + strings.Repeat("a", 65)} {
		if _, err := MACV1(id, key, [][]byte{[]byte("x")}, []byte(`{}`)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid key ID %q", id)
		}
	}
}

func TestMACV1KeySizeBounds(t *testing.T) {
	context := [][]byte{[]byte("scope")}
	for _, size := range []int{MinKeySize, MaxKeySize} {
		key := make([]byte, size)
		tag, err := MACV1("v1:test", key, context, []byte(`{}`))
		if err != nil {
			t.Fatalf("key size %d rejected: %v", size, err)
		}
		if ok, err := VerifyV1("v1:test", key, context, []byte(`{}`), tag[:]); err != nil || !ok {
			t.Fatalf("key size %d did not verify: %v", size, err)
		}
	}
	for _, size := range []int{MinKeySize - 1, MaxKeySize + 1} {
		key := make([]byte, size)
		if _, err := MACV1("v1:test", key, context, []byte(`{}`)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("key size %d accepted: %v", size, err)
		}
		if _, err := VerifyV1("v1:test", key, context, []byte(`{}`), make([]byte, 32)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("key size %d accepted by verifier: %v", size, err)
		}
	}
}

func TestCanonicalV1KeepsMissingNullAndUnicodeDistinct(t *testing.T) {
	inputs := []string{`{}`, `{"host":null}`, `{"host":"localhost"}`, "{\"name\":\"é\"}", "{\"name\":\"é\"}"}
	seen := make(map[string]bool)
	for _, input := range inputs {
		out, err := CanonicalV1([]byte(input))
		if err != nil || seen[string(out)] {
			t.Fatalf("distinct input collapsed: %q (%v)", input, err)
		}
		seen[string(out)] = true
	}
}

func FuzzCanonicalV1(f *testing.F) {
	for _, seed := range []string{`{}`, `{"a":[1,2,"\ud83d\ude80"]}`, `{"x":1,"\u0078":2}`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		out, err := CanonicalV1(raw)
		if err != nil {
			return
		}
		if !json.Valid(raw) {
			t.Fatal("accepted invalid input")
		}
		if !json.Valid(out) {
			t.Fatal("invalid JSON output")
		}
		again, err := CanonicalV1(out)
		if err != nil || !bytes.Equal(out, again) {
			t.Fatal("canonical output not stable")
		}
	})
}
