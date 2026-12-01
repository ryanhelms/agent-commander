package notices

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestClipKeepsWholeCharacters(t *testing.T) {
	long := strings.Repeat("é", 100)
	clipped := Clip(long, 128)
	if len(clipped) > 128 || !strings.HasSuffix(clipped, "…") || !json.Valid([]byte(`"`+clipped+`"`)) {
		t.Fatalf("clip = %q (%d bytes)", clipped, len(clipped))
	}
	if Clip("short", 128) != "short" {
		t.Fatal("short text must not change")
	}
}
