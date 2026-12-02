package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	codexAccountTimeout  = 2 * time.Second
	codexAccountMaxFrame = 64 * 1024
)

// queryCodexAccount reads optional display metadata from the selected profile.
func queryCodexAccount(ctx context.Context, env Env, executable, profile string) (account, plan string) {
	if ctx.Err() != nil || executableAt(executable) == "" || !filepath.IsAbs(profile) {
		return "", ""
	}
	info, err := os.Stat(profile)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", ""
	}
	if filepath.IsAbs(env.Home) {
		if standard, err := os.Stat(filepath.Join(env.Home, ".codex")); err == nil && os.SameFile(standard, info) {
			return "", ""
		}
	}

	timeout := codexAccountTimeout
	if env.Timeout > 0 {
		timeout = min(timeout, env.Timeout)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, executable, "app-server", "--listen", "stdio://")
	cmd.Dir = profile
	// The general harness environment includes login-related variables and
	// the caller's PATH. Confine HOME and CODEX_HOME to the selected profile.
	cmd.Env = []string{"HOME=" + profile, "CODEX_HOME=" + profile, "PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = nil // The cancellation hook below stops the group and closes both pipes.
	in, err := cmd.StdinPipe()
	if err != nil {
		return "", ""
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", ""
	}
	defer out.Close()
	if err := startCatalogProbe(ctx, cmd); err != nil {
		return "", ""
	}
	stop := sync.OnceFunc(func() {
		// Kill the whole group so a launcher shim cannot leave App Server behind.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = in.Close()
		_ = out.Close()
	})
	stopOnCancel := context.AfterFunc(ctx, stop)
	defer func() {
		stopOnCancel()
		stop()
		_ = cmd.Wait()
	}()

	send := json.NewEncoder(in)
	receive := bufio.NewReaderSize(out, codexAccountMaxFrame)
	if send.Encode(map[string]any{
		"id": 0, "method": "initialize",
		"params": map[string]any{"clientInfo": map[string]string{"name": "agent_commander", "version": "1"}},
	}) != nil || readCodexAccountReply(receive, "0") == nil {
		return "", ""
	}
	if send.Encode(map[string]string{"method": "initialized"}) != nil {
		return "", ""
	}
	if send.Encode(map[string]any{
		"id": 1, "method": "account/read",
		"params": map[string]bool{"refreshToken": false},
	}) != nil {
		return "", ""
	}
	var reply struct {
		Account *struct {
			Type  string `json:"type"`
			Email string `json:"email"`
			Plan  string `json:"planType"`
		} `json:"account"`
	}
	if err := json.Unmarshal(readCodexAccountReply(receive, "1"), &reply); err != nil ||
		ctx.Err() != nil || reply.Account == nil || reply.Account.Type != "chatgpt" {
		return "", ""
	}
	return reply.Account.Email, reply.Account.Plan
}

func readCodexAccountReply(receive *bufio.Reader, id string) json.RawMessage {
	for {
		line, err := receive.ReadSlice('\n')
		if err != nil || !utf8.Valid(line) {
			return nil
		}
		var frame map[string]json.RawMessage
		if json.Unmarshal(line, &frame) != nil || frame == nil {
			return nil
		}
		// Requests and notifications have a method. Even a server request
		// with our numeric ID cannot advance the handshake.
		if frame["method"] != nil || string(frame["id"]) != id {
			continue
		}
		result := frame["result"]
		if frame["error"] != nil || len(result) == 0 || result[0] != '{' {
			return nil
		}
		return result
	}
}
