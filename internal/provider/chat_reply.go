package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// A peer message is sent to a fresh text-only Claude turn. The process receives
// no Commander tools or project working directory.
func runChatReply(ctx context.Context, claude, message, jobDir string) (string, error) {
	dir, err := os.MkdirTemp(jobDir, "reply-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, claude, "--print", "--model", managedClaudeModel,
		"--safe-mode", "--tools", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--permission-mode", "dontAsk", "--disable-slash-commands", "--no-session-persistence",
		"--output-format", "json", "--system-prompt",
		"Answer this AC Chat message from the text alone. You have no tools or local project context. Give a concise plain-text answer of at most 1500 characters. If the question needs unavailable context, say so briefly.")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(message)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err = cmd.Start(); err != nil {
		return "", err
	}
	const outputLimit = 64 << 10
	output, readErr := io.ReadAll(io.LimitReader(stdout, outputLimit+1))
	if readErr != nil || len(output) > outputLimit {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	var result struct {
		Text  string `json:"result"`
		Error bool   `json:"is_error"`
	}
	if readErr != nil || waitErr != nil || len(output) > outputLimit ||
		json.Unmarshal(output, &result) != nil || result.Error {
		return "", errors.New("Claude did not complete the text-only reply")
	}
	reply := strings.TrimSpace(result.Text)
	encoded, _ := json.Marshal(reply)
	if reply == "" || len(encoded) > 4096 {
		return "", errors.New("Claude reply was empty or exceeded the AC Chat limit")
	}
	return reply, nil
}
