package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"agentcommander.network/hostkit"
	"agentcommander/internal/service"
)

// A peer message is sent to a fresh text-only provider turn. The process receives
// no Commander tools or project working directory.
func chatReplyInstructions() string {
	return "Answer this AC Chat message from the text alone. You have no tools or local project context. " +
		"Reply in plain text and include the full answer when it fits within " +
		strconv.Itoa(service.ManagedChatReplyMaxBytes) + " UTF-8 bytes. " +
		"Keep simple answers concise. If the question needs unavailable context, say so briefly."
}

// CheckChatReplyClient preflights the same direct CLI and profile that
// runChatReply uses. A text-only reply does not create an ACP session.
func (l *Local) CheckChatReplyClient(client string) error {
	_, err := l.checkChatReplyClient(client)
	return err
}

func (l *Local) checkChatReplyClient(client string) (string, error) {
	harness := "claude"
	if client == "codex" {
		harness = "codex"
	}
	_, legacy, err := runtimeSelection()
	if err != nil {
		return harness, err
	}
	if harness == "codex" && legacy {
		return harness, errors.New("managed Codex is unavailable in the legacy runtime")
	}
	plan, err := l.planLaunch(service.LaunchSpec{Client: client, ChatReplyOnly: true})
	if err == nil && plan.codex != nil {
		err = plan.codex.checkLogin()
	}
	return harness, err
}

func runChatReply(ctx context.Context, j job, jobDir string) (string, error) {
	dir, err := os.MkdirTemp(jobDir, "reply-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if j.Worker.Client == "codex" {
		if j.Codex == nil {
			return "", errors.New("the managed Codex profile is unavailable")
		}
		instructions, _ := json.Marshal(chatReplyInstructions())
		cmd = exec.CommandContext(ctx, j.Codex.Executable, "-a", "never", "exec",
			"--ignore-user-config", "--ignore-rules", "--ephemeral", "--sandbox", "read-only",
			"--skip-git-repo-check", "--disable", "shell_tool", "--disable", "apps", "--disable", "plugins",
			"--disable", "multi_agent", "--disable", "hooks", "--disable", "skill_search",
			"-c", `web_search="disabled"`, "-c", "mcp_servers={}", "-c", `model_reasoning_effort="low"`,
			"-c", "developer_instructions="+string(instructions), "--json", "-")
		cmd.Env = append(cmd.Environ(), "CODEX_HOME="+j.Codex.Profile)
	} else {
		cmd = exec.CommandContext(ctx, j.Claude, "--print", "--model", managedClaudeModel,
			"--safe-mode", "--tools", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
			"--permission-mode", "dontAsk", "--disable-slash-commands", "--no-session-persistence",
			"--output-format", "json", "--system-prompt", chatReplyInstructions())
	}
	var diagnostics codexThrottleDiagnostic
	if j.Worker.Client == "codex" {
		cmd.Stderr = &diagnostics
	}
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(j.Worker.Task)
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
	if waitErr != nil && diagnostics.throttled {
		return "", errors.New(hostkit.ChatProviderThrottled)
	}
	if readErr != nil || waitErr != nil || len(output) > outputLimit {
		return "", errors.New("the provider did not complete the text-only reply")
	}
	var text string
	if j.Worker.Client == "codex" {
		text, err = codexChatReply(output)
	} else {
		var result struct {
			Text  string `json:"result"`
			Error bool   `json:"is_error"`
		}
		err = json.Unmarshal(output, &result)
		if result.Error {
			err = errors.New("Claude did not complete the text-only reply")
		}
		text = result.Text
	}
	if err != nil {
		return "", err
	}
	reply := strings.TrimSpace(text)
	if reply == "" || len(reply) > service.ManagedChatReplyMaxBytes {
		return "", errors.New("the reply was empty or exceeded the AC Chat limit")
	}
	return reply, nil
}

func codexChatReply(output []byte) (string, error) {
	var answer string
	completed := false
	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		var event struct {
			Type string `json:"type"`
			Item struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return "", err
		}
		switch event.Type {
		case "turn.completed":
			completed = true
		case "turn.failed", "error":
			return "", errors.New("Codex did not complete the text-only reply")
		case "item.started", "item.updated", "item.completed":
			switch event.Item.Type {
			case "reasoning":
			case "agent_message":
				if event.Type == "item.completed" {
					answer = event.Item.Text
				}
			default:
				return "", errors.New("Codex attempted an action outside the text-only reply")
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	if !completed {
		return "", errors.New("Codex did not finish the text-only turn")
	}
	return answer, nil
}

// Keep only a bounded provider diagnostic line and expose the outcome code.
type codexThrottleDiagnostic struct {
	line      [2048]byte
	n         int
	throttled bool
}

func (d *codexThrottleDiagnostic) Write(data []byte) (int, error) {
	for _, b := range data {
		if b == '\n' {
			fragment := d.line[:d.n]
			d.throttled = d.throttled || bytes.Contains(fragment, []byte("codex_core::responses_retry:")) &&
				bytes.Contains(fragment, []byte("429 Too Many Requests"))
			d.n = 0
			continue
		}
		if d.n < len(d.line) {
			d.line[d.n] = b
			d.n++
		}
	}
	return len(data), nil
}
