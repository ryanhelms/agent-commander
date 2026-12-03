package argumentdigest

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateNetworkObjectBoundsEffectiveContent(t *testing.T) {
	// Ignore wire-only whitespace and escape spelling; actual Go encoding decides
	// whether the resulting request fits the device's separate body limit.
	cases := []struct {
		name, raw string
		valid     bool
	}{
		{"more than a MiB whitespace", `{"x":` + strings.Repeat(" ", 1<<20) + `1}`, true},
		{"128 KiB value", `{"x":"` + strings.Repeat("x", 128<<10) + `"}`, true},
		{"escaped value larger than wire limit", `{"x":"` + strings.Repeat(`\u0061`, 180000) + `"}`, true},
		{"effective minimum exact boundary", `{"x":"` + strings.Repeat("x", networkBodyLimit-len(`{"x":""}`)) + `"}`, true},
		{"effective minimum over boundary", `{"x":"` + strings.Repeat("x", networkBodyLimit-len(`{"x":""}`)+1) + `"}`, false},
		{"unicode near boundary", `{"x":"` + strings.Repeat("🦊", (networkBodyLimit-len(`{"x":""}`))/4) + `"}`, true},
		{"unicode over boundary", `{"x":"` + strings.Repeat("🦊", (networkBodyLimit-len(`{"x":""}`))/4+1) + `"}`, false},
		{"large valid number", `{"x":0.` + strings.Repeat("0", 129) + `1}`, true},
		{"escaped duplicate", `{"a":1,"\u0061":2}`, false},
		{"case distinct map keys", `{"K":1,"K":2}`, true},
		{"nested decoded duplicate", `{"a":[{"n":1,"\u006e":2}]}`, false},
		{"unpaired surrogate", `{"x":"\ud800"}`, false},
		{"valid surrogate pair", `{"x":"\ud83e\udd8a"}`, true},
		{"invalid utf8", string([]byte{'{', '"', 'x', '"', ':', '"', 0xff, '"', '}'}), false},
		{"trailing JSON", `{"x":1}{}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateNetworkObject([]byte(tc.raw))
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%t: %v", tc.valid, err)
			}
			if tc.valid {
				var v any
				d := json.NewDecoder(strings.NewReader(tc.raw))
				d.UseNumber()
				if err := d.Decode(&v); err != nil {
					t.Fatal(err)
				}
				encoded, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				if len(encoded) > networkBodyLimit {
					t.Fatalf("valid test fixture encoded to %d bytes", len(encoded))
				}
			}
		})
	}
}

func TestValidateNetworkObjectMatchesGoMaxDepth(t *testing.T) {
	for _, n := range []int{networkJSONMaxDepth, networkJSONMaxDepth + 1} {
		raw := []byte(`{"x":` + strings.Repeat("[", n-1) + `0` + strings.Repeat("]", n-1) + `}`)
		var value any
		stdErr := json.Unmarshal(raw, &value)
		err := ValidateNetworkObject(raw)
		if (err == nil) != (stdErr == nil) {
			t.Fatalf("depth %d: validator=%v encoding/json=%v", n, err, stdErr)
		}
	}
}

func TestValidateNetworkObjectNeverRejectsAcceptedEncodedSamples(t *testing.T) {
	samples := []string{
		`{"targets":[{"payload":{"z":"\u003c\u0026\u003e","é":"\ud83e\udd8a","n":9007199254740993}}]}`,
		`{"x":"` + strings.Repeat(`\n`, 100000) + `"}`,
		`{"a":[true,false,null,0,1.2300,1e-15,{"x":"y"}]}`,
		`{"x":"` + strings.Repeat(" ", networkBodyLimit-len(`{"x":""}`)) + `"}`,
	}
	for _, raw := range samples {
		var v any
		d := json.NewDecoder(bytes.NewBufferString(raw))
		d.UseNumber()
		if err := d.Decode(&v); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if len(encoded) <= networkBodyLimit {
			if err := ValidateNetworkObject([]byte(raw)); err != nil {
				t.Fatalf("encoded %d bytes was rejected: %v", len(encoded), err)
			}
		}
	}
}
