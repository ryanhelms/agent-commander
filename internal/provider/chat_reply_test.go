package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentcommander/internal/service"
)

func TestChatReplyIsAnIsolatedTextTurn(t *testing.T) {
	dir := t.TempDir()
	command := filepath.Join(dir, "claude-fixture")
	script := `#!/bin/sh
set -eu
case "$PWD" in */reply-*) ;; *) exit 2 ;; esac
[ "$1" = "--print" ]
[ "$3" = "opus" ]
[ "$4" = "--safe-mode" ]
[ "$5" = "--tools" ] && [ -z "$6" ]
[ "$7" = "--strict-mcp-config" ]
[ "$9" = '{"mcpServers":{}}' ]
IFS= read -r prompt || [ -n "$prompt" ]
[ "$prompt" = 'Why does ice float?' ]
printf '%s\n' '{"result":"Ice is less dense than liquid water.","is_error":false}'
`
	if err := os.WriteFile(command, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	answer, err := runChatReply(t.Context(), job{Claude: command, Worker: service.LaunchSpec{Client: "claude", Task: "Why does ice float?"}}, dir)
	if err != nil || answer != "Ice is less dense than liquid water." {
		t.Fatalf("answer = %q, err = %v", answer, err)
	}
}

func TestChatReplyPreservesMultibyteAnswer(t *testing.T) {
	dir := t.TempDir()
	command := filepath.Join(dir, "claude-fixture")
	text := strings.Repeat("🌐", 1300)
	result, err := json.Marshal(map[string]any{"result": text, "is_error": false})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(command, []byte("#!/bin/sh\nprintf '%s\\n' '"+string(result)+"'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	got, err := runChatReply(t.Context(), job{Claude: command, Worker: service.LaunchSpec{Client: "claude", Task: "Reply with the sample."}}, dir)
	if err != nil || got != text {
		t.Fatalf("multibyte reply returned %d bytes, error %v", len(got), err)
	}
}
