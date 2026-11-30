package main

import (
	"strings"
	"testing"
)

// The usage text is built from the listed commands, so each listed command
// must be reachable by its name and its usage lines must appear in order.
func TestUsageIsBuiltFromTheCommandList(t *testing.T) {
	seen := map[string]bool{}
	text, at := usageText(), 0
	for _, c := range systemCommands() {
		if c.name == "" || seen[c.name] {
			t.Fatalf("command name %q is empty or listed twice", c.name)
		}
		seen[c.name] = true
		if (c.run == nil) == (c.call == nil) {
			t.Fatalf("command %s needs exactly one of run and call", c.name)
		}
		if found, _ := findCommand(c.name); found.name != c.name {
			t.Fatalf("findCommand(%q) found %q", c.name, found.name)
		}
		if c.usage == "" {
			continue
		}
		i := strings.Index(text[at:], c.usage+"\n")
		if i < 0 {
			t.Fatalf("usage for %s is missing or out of order", c.name)
		}
		at += i + len(c.usage)
	}
	if !strings.HasPrefix(text, usageHeader+"\n") || !strings.HasSuffix(text, "\n\n"+usageFooter) {
		t.Fatalf("usage text lost its header or footer:\n%s", text)
	}
}
