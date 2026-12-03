package argumentdigest

import (
	"bytes"
	"errors"
	"testing"
)

func TestValidateMigrationObjectBoundsAndSemantics(t *testing.T) {
	for _, tc := range []struct {
		name  string
		raw   []byte
		valid bool
	}{
		{"case distinct maps", []byte(`{"host":{"mac":1,"MAC":2}}`), true},
		{"exact duplicate", []byte(`{"a":{"x":1,"x":2}}`), false},
		{"escaped duplicate", []byte(`{"a":1,"\u0061":2}`), false},
		{"invalid unicode escape", []byte(`{"x":"\ud800"}`), false},
		{"invalid unicode bytes", []byte("{\"x\":\"\xff\"}"), false},
		{"trailing document", []byte(`{} {}`), false},
		{"non-object", []byte(`[]`), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateMigrationObject(tc.raw)
			if (err == nil) != tc.valid {
				t.Fatalf("validation = %v", err)
			}
		})
	}
	boundary := append([]byte(`{}`), bytes.Repeat([]byte(" "), MigrationObjectMaxInput-2)...)
	if err := ValidateMigrationObject(boundary); err != nil {
		t.Fatalf("boundary: %v", err)
	}
	if err := ValidateMigrationObject(append(boundary, ' ')); !errors.Is(err, ErrInvalid) {
		t.Fatalf("over limit: %v", err)
	}
	// Existing network validation intentionally accepts a whitespace-heavy raw
	// body when its effective size is small; the new profile does not alter it.
	if err := ValidateNetworkObject(append(boundary, ' ')); err != nil {
		t.Fatalf("network compatibility: %v", err)
	}
}

func TestValidateMigrationObjectDepthBound(t *testing.T) {
	within := append([]byte(`{"x":`), bytes.Repeat([]byte("["), networkJSONMaxDepth-1)...)
	within = append(within, '0')
	within = append(within, bytes.Repeat([]byte("]"), networkJSONMaxDepth-1)...)
	within = append(within, '}')
	if err := ValidateMigrationObject(within); err != nil {
		t.Fatalf("within depth: %v", err)
	}
	over := append([]byte(`{"x":`), bytes.Repeat([]byte("["), networkJSONMaxDepth)...)
	over = append(over, '0')
	over = append(over, bytes.Repeat([]byte("]"), networkJSONMaxDepth)...)
	over = append(over, '}')
	if err := ValidateMigrationObject(over); !errors.Is(err, ErrInvalid) {
		t.Fatalf("over depth: %v", err)
	}
}

func TestValidateMigrationObjectAllowsLargeOpaqueValues(t *testing.T) {
	// This profile is bounded by input bytes, not CanonicalV1's value count or
	// number token limits. Legacy opaque data can legitimately exceed both.
	raw := append([]byte(`{"items":[`), bytes.Repeat([]byte("0,"), 17000)...)
	raw = append(raw, []byte(`0],"number":`)...)
	raw = append(raw, bytes.Repeat([]byte("1"), MaxNumber+1)...)
	raw = append(raw, '}')
	if err := ValidateMigrationObject(raw); err != nil {
		t.Fatalf("large legacy object: %v", err)
	}
	if _, err := CanonicalV1(raw); !errors.Is(err, ErrInvalid) {
		t.Fatalf("canonical limits changed: %v", err)
	}
}
